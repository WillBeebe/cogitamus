# Which question is worth asking?

[Hear uncertainty alone](curiosity-evidence/cold/conversation.wav) · [Hear the learned policy](curiosity-evidence/learned/conversation.wav) · [Switch witnesses](curiosity-evidence/birch/conversation.wav) · [Inspect the results](curiosity-results.json)

Elora knows that Ben plans to give a book to his brother. There are six possible brothers. Another plan involves Kate’s teammate, with eight candidates. Elora can ask the Mac only one question. Who should it ask about?

The question about Kate could settle more uncertainty. But if the witness rarely knows about teammates, asking about Ben can be worth more. In this experiment the mind **learns the chance of getting a useful answer** from feedback. The set of possible questions, the witness profile, the candidate names and the way to value information are supplied.

## What changed with practice

Each of 16 training seeds got one question per training case. We froze the estimates at four checkpoints and tested each seed on the same 4,096 unseen cases at every checkpoint. The aggregate contains 65,536 distinct simulated cases. The two budgets use the same cases.

| Training questions per seed | Mean bits gained with one question | Mean bits gained with two questions |
|---:|---:|---:|
| 0 | 1.506 | 2.795 |
| 32 | 2.012 | 3.096 |
| 128 | 2.027 | 3.174 |
| 1,024 | **2.072** | **3.238** |

The one-question improvement over asking about the largest unknown first was **0.567 bits, or 37.6%**. The paired 95% interval was 0.555 to 0.578 bits. With two questions the improvement was **0.443 bits, or 15.8%**, with an interval of 0.433 to 0.452 bits. Every training seed improved at both budgets. Intervals use paired differences between policies within each seed and Student’s t across the 16 seed means.

| Ranking policy | Bits with one question | Bits with two | Mean plans resolved with one |
|---|---:|---:|---:|
| Ask nothing | 0 | 0 | 0 |
| Uniform random | 1.021 | 2.045 | 0.498 |
| Largest candidate set first | 1.506 | 2.795 | 0.502 |
| Learn one rate per role across both profiles | 1.430 | 2.788 | 0.501 |
| Most likely to get an answer | 1.840 | 3.191 | **0.900** |
| Learned rate × uncertainty | **2.072** | **3.238** | 0.787 |
| Same calculation with true probabilities | 2.078 | 3.251 | 0.799 |

The goal matters. Chasing the highest answer rate resolved more individual plans. With two questions it even had a slightly higher expected chance of naming the recipient of a randomly chosen plan, 56.19% versus 55.44%. That metric allows uniform guesses on unanswered plans. The learned information policy put more value on resolving larger sets of possibilities.

## Where it failed

- With the two witnesses’ abilities reversed after training, the frozen policy gained only **0.563 bits** versus **1.498** for largest set first. The old estimates actively hurt.
- Retraining and testing with all questions equally answerable produced **1.473 bits** versus **1.499**. Learning noisy differences was a small disadvantage.
- Applying the learned history of the opposite profile in the normal test produced **0.560 bits**. Matching the profile to its history is essential.

These are controlled synthetic tests of learning to rank questions. They do not establish that the mind can discover a person’s identity, assign reliable confidence to arbitrary human replies or invent the questions themselves.

## How the lab works

Four independent plans each have an unknown recipient drawn uniformly from a supplied list. A witness either gives the true name or supplies no information. Whether the witness knows is drawn independently of the name. A definite answer to an eight-name question rules out seven alternatives and removes three bits. An unknown answer removes zero. With these assumptions expected gain is exactly the probability of a usable answer multiplied by log₂ of the candidate count.

The [native policy](../curiosity/policy.go) starts with one virtual success and one virtual failure for each witness profile and relationship. Each selected answer updates just that pair’s counts. The estimate is (successes + 1) / (questions + 2). During training 20% of choices are uniform exploration in expectation. During testing the counts are frozen and selection is greedy without replacement. The second question does not depend on the first reply because this design makes the targets independent.

The [simulator](../curiosity/bench/world.go) balances two witness profiles and shuffles names, roles, objects, list sizes and option order. Its hidden probabilities are shown below. The learner never receives this table.

| Synthetic profile | Brother | Cousin | Teammate | Colleague |
|---|---:|---:|---:|---:|
| Cedar | 90% | 66% | 34% | 10% |
| Birch | 10% | 34% | 66% | 90% |

Training list sizes are 2, 4, 4 and 8. Test sizes are 2, 3, 6 and 8 with disjoint actors, recipients and objects. The roles and profile labels are familiar. Each policy faces the same precomputed possible answers within a test case. The true-probability comparison knows the probabilities, not which answers will happen to be available.

## Verify the Fari path

We independently replayed the first seed through [1,024 fresh pairs of signed local minds](curiosity-evidence/signed-training.json). Only the witness received the available names. Each learner received the public plans, its previous counts, the profile and, on 204 exploration turns, a random option index. The [Go peer](curiosity.go) selected the remaining questions itself. The harness verified the updated counts after every exchange. All eight final pairs of counts matched the fast simulation exactly.

The question is charged when signed. Unanswered, tentative, conflicting or off-list reports cost a turn and get zero credit. Tests cover zero budget, excess requests, repeated requests, invalid configurations and attempts to supply a local answer to the learner. Credit assumes the witness is truthful. A signature establishes provenance, not factual correctness.

For the [Mac and Elora demonstration](curiosity-evidence/learned/trace.json), the first seed’s frozen counts ran on the Linux host. The Mac had a fixed set of direct relationship facts. The same Cedar facts produced 2.585 bits from two questions [without learned rates](curiosity-evidence/cold/trace.json) and 4.585 [with them](curiosity-evidence/learned/trace.json). The [Birch example](curiosity-evidence/birch/trace.json) changed the first question to Alex’s colleague. Each run used a fresh call and rejected an extra request.

These three small demonstrations are separate from the benchmark. The plans and witness facts were supplied as structured inputs. The devices exchanged signed Fari messages and synthesized speech locally. No human recordings or speech recognition were used to score these trials.

## Run it

From the repository root, the text lab, training replay and public audits work without speech models.

```sh
./lab/talk/run.sh curiosity-text --profile cedar --policy cold --budget 1
./lab/talk/run.sh curiosity-text --profile cedar --policy learned --budget 1
./lab/talk/run.sh curiosity-bench | diff - lab/talk/curiosity-results.json
./lab/talk/run.sh curiosity-check | diff - lab/talk/curiosity-evidence/signed-training.json
./lab/talk/run.sh curiosity-audit
./lab/talk/run.sh curiosity-audit curiosity-evidence/cold/trace.json
./lab/talk/run.sh curiosity-audit curiosity-evidence/birch/trace.json
```

Follow the [two-device setup](DEVICES.md) on both machines with the same checkout, including `lab/curiosity`. Then start a loopback console on the Mac.

```sh
./lab/talk/run.sh curiosity-serve --port 8181 \
  --target user@host --remote-root /absolute/path/to/cogitamus
```

Open [the local lab](http://127.0.0.1:8181/), keep the question budget fixed and compare the rankings. Switch the witness and watch the order change. The page uses a new pair of processes for every round. For a saved run, replace `curiosity-serve --port 8181` with `curiosity-demo --profile cedar --policy learned --budget 2 --output /tmp/new-curiosity-run`. Use a fresh absolute directory and add `--host-key-alias` if needed.
