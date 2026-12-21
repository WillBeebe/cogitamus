<p align="center">
  <img src="assets/logo.svg" width="72" height="72" alt="Cogitamus" />
</p>

<h1 align="center">Cogitamus</h1>

<p align="center">
  <em>cō·gi·tā·mus</em> (Lat. “we think”) — <strong>Four messages. Same weights. Then a fixed rule tied.</strong><br />
  Studies how models teach one another through shared signed <a href="https://fari.fyi/">Fari</a> examples without updating weights.
</p>

<p align="center">
  <a href="https://cogitamus.fyi/">Website</a> ·
  <a href="https://cogitamus.fyi/#cogito">Explore Cogito</a> ·
  <a href="lab/README.md">Reproduce Results</a> ·
  <a href="https://catena.fyi/engineering.html">Blueprints</a> ·
  <a href="https://catena.fyi/">Catena</a> ·
  <a href="https://fari.fyi/">Fari</a> ·
  <a href="site/agents.md">Agent Brief</a> ·
  <a href="LICENSE">Apache-2.0</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/stack-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/stack-light.svg" />
    <img src="assets/stack-light.svg" width="840" alt="Cogitamus light header plate: The lesson press — primer paper with vermilion and cobalt cut-paper minds" />
  </picture>
</p>

> [!NOTE]
> **Research Satellite** · **[Apache-2.0](LICENSE)** · Preserves negative controls explicitly: a deterministic rule solved both benchmark tasks just as well; whether a learned model chooses better queries under uncertainty remains an open question. Local replay builds offline via `python3 site/build.py`.

## The school of small minds · Four messages. Same weights.

Give a tiny model a task it barely knows. Leave its weights alone. Let another model send it four signed lessons. Ask again.

In one study, the listener went from one answer in three (`384 / 1,152`) to `1,152` out of `1,152`. Then we tried a fixed rule. It tied (`1,152 / 1,152`). So what did the lesson carry?

Keep the tie in the opening — it is the invitation to run the next experiment. [Nectere](https://nectere.fyi/) is where small models go to work; Cogitamus is where you are allowed to doubt the explanation for why they work.

## Can Atlas learn how to learn?

Give each new mind two readings on an unfamiliar device. What can its predecessor teach it? In two independent simulations Atlas learned which observation to buy and how much to trust each signal. With the same practice it also learned how to mix four strategies, from keeping all evidence to starting fresh. Explore the gains, the cost of trusting a stale lesson and the cases where transfer fails.

[Run the study](lab/metalearn/README.md) · [Explore the learning rules](lab/metalearn/strategy.md) · [Inspect the signed lessons](lab/metalearn/handoffs.json)

## Can Atlas choose its own experiments?

Eight generations get twelve readings each. Each mind chooses where to measure and hands its successor a signed Fari lesson. On two sets of synthetic sensors, Atlas beat balanced practice and starting over. Letting the planner read older lessons showed no clear advantage once both systems could pool the evidence. On unrelated sensors, inheritance hurt.

[Run the study](lab/curriculum/README.md) · [Read the plan](lab/curriculum/protocol.md) · [Check all four panels](lab/curriculum/results.json)

## Cogitamus Base v0.1

[Recursive neighborhoods](base/neighborhood/README.md) let a reader check an isolated surprise with a distant peer before waking the wider graph. Try three windows with the pinned Memoria room or [compare four routes](https://fari.fyi/memoria/neighborhood.html).

[Learning who to ask](https://fari.fyi/memoria/partners.html) extends the reader with a persistent contact list. A fresh reader can reuse verified replies, drop a contact when predictions fail and check whether a remembered peer has become useful again.

Can practice with a scale change the question a new mind asks? A Go learner updates a Memoria room after each training block. It sends two learned parameters through Fari. On a second machine, a fresh mind uses them to choose one question per turn. Explore the gains when a witness changes specialties and the cost when the witness stays consistent.

[Run Base](lab/base/README.md) · [Inspect the signed lesson](lab/base/lesson.json) · [Compare policies](lab/base/results.json) · [Explore live replay](https://cogitamus.fyi/)

## When should Atlas forget?

A reliable teacher starts making mistakes. Another earns back Atlas’s trust. Follow the two histories, choose how many checks you would remember and see whether learning the order of mistakes helps on unfamiliar instruments.

[Explore adaptive forgetting](lab/talk/FORGETTING.md) · [Listen to sample 4](lab/talk/forgetting-evidence/4.wav) · [Inspect the signed sessions](lab/talk/forgetting-evidence/trace.json) · [Compare memory rules](lab/talk/forgetting-results.json)

## Which teachers should Atlas question?

Eight teachers send models through Fari. Atlas gets two independent checks. A teacher reporting one error in 64 looks reliable, but Atlas remembers 18 disagreements in 44 encounters. Watch what happens when it checks again.

[Replay independent skepticism](lab/talk/SKEPTICISM.md) · [Hear sample 2](lab/talk/skepticism-evidence/2.wav) · [Inspect the signed sessions](lab/talk/skepticism-evidence/trace.json) · [Compare the replication](lab/talk/skepticism-holdout.json)

## Can Atlas teach another mind when to doubt a model?

The same lesson crosses two computers twice. One Fari token changes. When it carries the teacher’s error count, the pupil requests new observations, proposes its own revision and tests it on 32 reserved readings. Follow the handoff, change the acceptance threshold and see when a confident teacher can still mislead the pupil.

[Explore teaching uncertainty](lab/talk/UNCERTAINTY.md) · [Hear the pupil](lab/talk/uncertainty-evidence/2.wav) · [Compare the controls](lab/talk/uncertainty-results.json) · [Check the replication](lab/talk/uncertainty-holdout.json)

## Can Atlas tell when its model falls short?

Atlas misses 26 of 64 checks. It tries a larger rule and misses 18. One more expansion leaves a single miss. The learner sends its rule and eleven weights through Fari to a fresh planner on a second machine. Try stopping a round early and watch the planner change its tests.

[Explore recursive discovery](lab/talk/RECURSIVE.md) · [Hear the handoff](lab/talk/recursive-evidence/3.wav) · [Compare search budgets](lab/talk/recursive-results.json) · [Check the replication](lab/talk/recursive-holdout.json)

## Can Atlas teach a nonlinear model?

When an instrument reverses its answer, eleven weights alone can miss the pattern. One Atlas searches for a rule and sends the rule and its fitted weights through Fari. A second Atlas on another machine uses the model to find a hidden key.

[Explore the experiment](lab/talk/STRUCTURE.md) · [Hear the rule](lab/talk/structure-evidence/2.wav) · [Compare the models](lab/talk/structure-results.json)

## Can Atlas learn the instrument?

A sensor gives one bit per placement. Atlas calibrates it, sends eleven weights to a fresh planner and gives that planner two measurements to find a hidden key. Try changing the weights, then follow what eight successive learners can pass along.

[Explore the experiment](lab/talk/DISCOVERY.md) · [Inspect the weight transfers](lab/talk/discovery-evidence/trace.json) · [Compare the results](lab/talk/discovery-results.json)

## Can Atlas invent a test?

Every witness says the key is in parcel A. Atlas has two uses of a balance, four sealed parcels and one loose weight. Follow the experiment it designed, try your own arrangement and see what happens when the balance weighs a decoy.

[Explore the study](lab/talk/INVENTION.md) · [Hear Atlas find the key](lab/talk/invention-evidence/2.wav) · [Compare the designs](lab/talk/invention-results.json)

## Who checks the verifier?

When a verifier starts repeating the original instrument’s mistakes, Atlas can spend both checks on one station to hear a third opinion. See when it switches, how it handles genuine agreement and what happens if all three sources share the error.

[Follow the investigation](lab/talk/VERIFIER.md) · [Hear the second conflict](lab/talk/verifier-evidence/3.wav) · [Compare the stricter rule](lab/talk/verifier-holdout.json)

## What would make Atlas doubt itself?

Four matching replies convinced Atlas to stop checking an unreliable observation. Replay the next 56 shifts and see what happens if Atlas asks whether one dissenting reply would have changed the value of another check.

[Explore intellectual humility](lab/talk/HUMILITY.md) · [Hear the first two disagreements](lab/talk/humility-evidence/2.wav) · [Compare the controls](lab/talk/humility-results.json)

## Eight disagreements. Two independent checks.

Atlas has two chances to ask a separate instrument for help. Watch it use past checks to decide which readings to trust, then change the history and see where it spends the same budget.

[Explore independent verification](lab/talk/VERIFICATION.md) · [Hear the correction](lab/talk/verification-evidence/2.wav) · [Compare the policies](lab/talk/verification-results.json)

## What if every reader is wrong together?

Atlas changes one observation setting at a time and tests the most promising change on fresh targets. In one trial it finds a way around a shared fault and corrects a delivery plan. In another, exactly the same evidence leads it astray.

[Explore active experimentation](lab/talk/INTERVENTION.md) · [Hear Atlas change its mind](lab/talk/intervention-evidence/2.wav) · [Compare six conditions](lab/talk/intervention-results.json)

## When six readers agree, how many witnesses are there?

Atlas compares two views of each unknown target. When six readers change together, it turns to a badge record and a scale for an independent check. Follow a mistaken key assignment across three minds, then try the case where every reader shares a persistent error.

[Explore shared errors](lab/talk/SHARED.md) · [Listen to the correction](lab/talk/shared-evidence/2.wav) · [Compare seven conditions](lab/talk/shared-results.json)

## Can a mind tell when its instruments fail?

Three of six readers quietly become unreliable. Atlas compares how often pairs of readers agree on targets with no answer key. Watch its choice of questions change, follow a correction from Atlas across the reader hierarchy, and see why a fault shared by every reader escapes detection.

[Run the calibration lab](lab/talk/CALIBRATION.md) · [Hear Atlas change course](lab/talk/calibration-evidence/3.wav) · [Inspect the paired results](lab/talk/calibration-results.json)

## Can a mind investigate a mistake?

Grace’s cousin should get the spare key. One report names Mae and another names Ivy. Atlas has three chances to inspect an anonymous pickup slip. It chooses each test from the evidence so far, then decides whether to correct two other minds. In one trial, its evidence points to Ella, whom neither report mentioned.

[Follow the investigation](lab/talk/INVESTIGATION.md) · [Hear the third possibility](lab/talk/investigation-evidence/4.wav) · [Compare question strategies](lab/talk/investigation-results.json)

## What happens when a belief turns out to be wrong?

Atlas sent a stale record naming Mae for the red locker, and a downstream listener received a plan built on it. When a confirmed record named Ivy, Atlas corrected the intermediate reader, which corrected the downstream listener. The key moved to the blue route. A separate parcel kept the red stop on the schedule.

[Trace the correction](lab/talk/REVISION.md) · [Hear the revised plan](lab/talk/revision-evidence/6.wav) · [Find every lab page](lab/README.md#lab-pages)

## Which source should a learner trust?

Two witnesses said Ian. One was quoting the other. The learner counted one observation, asked an independent source and correctly switched to Tara. Across 65,536 synthetic test cases, choosing the best available source for the topic reached 89.36% accuracy. Asking the first eligible independent source with the same budget reached 83.34%.

[Explore the trust lab](lab/talk/TRUST.md) · [Hear the shared source](lab/talk/trust-evidence/27.wav) · [Hear a confident mistake](lab/talk/trust-evidence/31.wav)

## When the witness changes

The Mac quietly changes which questions it can answer. The learner gets one question per turn. On turn 37 it revises a belief that used to serve it well. On turn 38 it tests another topic.

[Explore adaptive curiosity](lab/talk/ADAPTIVE.md) · [Hear the missed answer](lab/talk/adaptive-evidence/37.wav) · [Hear the next question](lab/talk/adaptive-evidence/38.wav)

## Which question is worth asking?

The learner has four unresolved plans and can ask the Mac just one question. After learning which kinds of questions each witness tends to answer, it gained 2.07 bits per question across 65,536 simulated test cases. Asking about the largest unknown first gained 1.51 bits. The advantage disappeared when the witnesses switched specialties.

[Compare the policies](lab/talk/CURIOSITY.md) · [Hear the untrained choice](lab/talk/curiosity-evidence/cold/conversation.wav) · [Hear the learned choice](lab/talk/curiosity-evidence/learned/conversation.wav)

## Who asks first?

Tell the learner that Ben plans to give a book to his brother. The learner asks who his brother is. Tell the Mac that it’s Sam. The learner picks up the conversation on its own and asks whether Ben has given him the book yet.

[Listen to the two-device exchange](lab/talk/initiative-evidence/conversation.wav) · [Try conversational initiative](lab/talk/INITIATIVE.md) · [See the controls](lab/talk/initiative-results.json)

## Ask the same question twice

[Listen to a 34-second conversation](lab/talk/demo/conversation.wav) · [Try it on your computer](lab/talk/README.md) · [Inspect the signed exchange](lab/talk/demo/trace.json)

“Where are my keys?” The keys are in a blue bag. Move the bag from the kitchen to the office and play the identical question again. The answer changes. Ask “How do you know?” to hear the two facts that support it.

The conversation lab uses local speech recognition and synthesis, signed Fari messages and a small memory graph. Both voices in the sample are synthetic. It handles a bounded set of questions, corrections and clarifications. The [spoken digit lab](lab/human/README.md) shows the earlier step from human audio to the frozen routing model.

## Tell one mind, ask another

Two independent Cogitamus processes each learn one location. A signed Fari request and reply deliver the missing fact, enabling the listener to answer after the teacher exits. Across 20 synthetic worlds, complete answers went from 0 to 20 and returned to 0 when imported memory was cleared.

[Listen to the demonstration](lab/talk/collective-demo/conversation.wav) · [Reproduce the experiment](lab/talk/COLLECTIVE.md) · [Inspect the verified exchanges](lab/talk/collective-demo/trace.json)

The [two-device voice lab](lab/talk/DEVICES.md) repeats this experiment across a Mac and a separate Linux computer with local speech processing on each. It includes a microphone console, a synthesized conversation and a proof using a public human question recording.

The [open-name dialogue lab](lab/talk/LANGUAGE.md) explores unfamiliar names and uncertainty. Two minds can communicate a new name without a fixed entity dictionary, retain tentative and conflicting reports, ask for clarification and attribute their answers to the originating report.

## Did Ben follow through?

Tell one mind that Sam is Ben’s brother. Tell the other that Ben plans to give his brother a book. It can now name the intended recipient while keeping track of who still has the book. Report the handoff and ask the same recorded question again.

[Hear the two devices](lab/talk/event-evidence/conversation.wav) · [Try the events lab](lab/talk/EVENTS.md) · [Hear a name mix-up and clarification](lab/talk/event-evidence/clarified/conversation.wav)

## What changes when a model gets a lesson?

**Cogitamus** means *we think*. Two independently trained teachers each see one input of a routing problem vary. Each sends two examples through a signed [Fari](https://fari.fyi/) conversation. Only then do we generate the questions. The listener has 2,459 parameters, and we keep every one of them fixed.

| Replay the synthetic routing task | Correct decisions per run | Accuracy |
|---|---:|---:|
| [Before teaching](https://cogitamus.fyi/#collective/before) | 384 / 1,152 | 33.3% |
| [With four examples](https://cogitamus.fyi/#collective) | 1,152 / 1,152 | 100% |
| [After clearing memory](https://cogitamus.fyi/#collective/reset) | 384 / 1,152 | 33.3% |
| Examples from another world | 397 / 1,152 | 34.5% |
| Fixed teacher and symbolic rule | 1,152 / 1,152 | 100% |

In the [first recorded trial](lab/lessons/README.md), one teacher shows a change at 2 and the other shows a change at 7. Neither sees the pair (3, 7). The listener combines both changes and chooses route 2. Reset the examples and the advantage disappears.

**Cogito** means *I think*. One model has a single question to spend before choosing a patch. A project has tried three times and its retry limit is three. Does the first attempt count? One reply means stop. The other permits a fourth attempt.

In the [patch pilot](lab/patch/README.md), a 25-parameter scorer selected a passing repair in all 2,048 synthetic retry and permission cases. [Silence](https://cogitamus.fyi/#cogito/silent) cut that to 1,024. [Swapping the replies](https://cogitamus.fyi/#cogito/swapped) brought it to zero.

In the [compiler experiment](lab/compiler/README.md), a freshly trained scorer helped recover four missing rows of Fari’s own operator table using 11 answers from the parser. A fixed rule tied it. The restored Fari source and generated Go matched the originals byte for byte.

In the [asynchronous actor experiment](lab/async/README.md), a compiler review suggested a decimal spelling that might behave differently across Go and Erlang. Cogito selected a failing audiovisual trace on probe 7, tying a fixed boundary rule. The reduced seven-event trace now passes on both targets.

## Try it locally

Use Go 1.26 or later to check the recorded results. The optional static replay uses Python 3.9 or later to build and serve the site. Both use only standard libraries.

```sh
git clone https://github.com/WillBeebe/cogitamus.git
cd cogitamus
go run ./lab/check
python3 site/build.py
python3 -m http.server 8080 --bind 127.0.0.1 --directory site/dist
```

Open `http://127.0.0.1:8080/` locally (or visit [cogitamus.fyi](https://cogitamus.fyi/)). Each dot represents one decision. Select **Before**, **Taught** and **Reset**, then switch to **Cogito** to exchange the replies. The page replays local data and makes no inference requests.

To train fresh models and replay the signed exchanges, install Go 1.26+, a C compiler, Bash and uv, then run

```sh
./lab/verify.sh
```

The [lab guide](lab/README.md) covers pinned dependencies, exact comparisons and offline runs. The reference pilots ran on a Mac with zero cloud spend. No account or API key is required.

## What the evidence supports

A fixed rule tied both models. The listener could use short lessons within a known family of routing rules. The patch scorer had an engineered clue to the useful question. Three training seeds reproduced the scores on shared test cases. These results leave open whether learning helps when the relevant structure is unknown.

The [follow-up experiment](lab/lessons/INTERACTION.md) makes three different rules agree on all four lessons. A single programmed question can separate them. Learning **which** question to ask when the rules are uncertain is the next challenge.

| Inspect | Source | Recorded evidence |
|---|---|---|
| Teachers and frozen listener | [Model](lab/lessons/model.py) · [Replay](lab/lessons/replay.py) | [Routing results](lab/lessons/results.json) |
| Individual patch selection | [Pilot](lab/patch/pilot.py) | [Patch results](lab/patch/results.json) |
| Hidden interactions | [Decoder](lab/lessons/interaction.py) | [Results](lab/lessons/interaction.json) |
| Message delivery | [Signed lessons](lab/wire) · [Clarification](lab/probe) | [Wire format](lab/wire/README.md) |

## Around Cogitamus

[00 · Catena](https://catena.fyi/) ([Collection](https://catena.fyi/#collection) · [Engineering](https://catena.fyi/engineering.html) · [Roadmap](https://github.com/WillBeebe/catena/blob/main/ROADMAP.md)) · [01 · Comlink](https://comlink.fyi/) · [02 · Nexum](https://nexum.fyi/) · [03 · Fari / faric](https://fari.fyi/) · [04 · Nectere](https://nectere.fyi/)

[Nexum](https://nexum.fyi/) supplies identities and relationships. [Fari](https://fari.fyi/) expresses the lessons. The Go adapters use [Nectere](https://nectere.fyi/)’s Fari implementation in memory. For live private calls, see [Comlink](https://comlink.fyi/).

The [Catena](https://catena.fyi/) collection also covers [worker records](https://fides.fyi/), [compute reservations](https://fabrica.fyi/), [agreement terms](https://pactum.fyi/), [reproducible builds](https://speculum.fyi/) and [stale evidence](https://vestigium.fyi/).

## Contributing

Run `python3 -m unittest discover -s site`, `go test -race -mod=readonly ./lab/...`, `go vet -mod=readonly ./lab/...` and `./lab/talk/run.sh check`. For changes to an experiment, include the baseline, the counterfactual and the command that reproduces the result. See [NOTICE](NOTICE) for audio credits and separate data terms.
