# Pkg 05 Confirmation Manifest Report (`prereg-cnf-manifest-20261223`)

- **Schema:** `resilience-confirmation-manifest-v1` (`resilience-v1`)
- **Manifest Digest:** `e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61`
- **Pre-Accord Candidate Digest:** `6d5a3f84a207344fc667adbba3e8340a2d9b04f103f18d6dc776c047a4a5a944`
- **Accord Gate:** `gate-prereg-freeze` (approved=`true`, quorum_digest=`d722004359ee83aa1a0dea6725c710f9e42bf377b9ef5b69440f818551ff84a3`)
- **Sealed Audit:** blinding_passed=`true`, global_math_rand=`0`, confirmation_keys_unopened=`true`, audit_digest=`4ba89c161d035a73b533718574a4bde528e668770cf6e0a5a93e28a460b494c3`

## 1. Frozen Selection-Split Competitors

- **Selection Worlds (`selection`):** `12` (start index `0`)
- **Frozen Best Sparse 4-Control Competitor:** `g-DNLC-e05` (mask `DNLC`, edges `[{D N} {N D} {D C} {C D}]`, selection score `91.7535%`)
- **Frozen Simple Competitor (`lower_cost_verified=true`):** `repeated_reader` (score `55.9028%`, `baseline_none_repeated_reader_majority_vote`)

## 2. Raw Empirical Selection-Split Bootstrap (10,000 Resamples, Bonferroni alpha=0.01)

- **Surplus `S(overlap)`:** `-5.1215` (99% one-sided lower bound `-9.0278`, margin `>= 3.0`)
- **Overlap Gain `G`:** `4.0799` (99% one-sided lower bound `2.6042`, margin `>= 2.0`)
- **Damage Advantage `R`:** `-1.1285` (99% one-sided lower bound `-4.1667`, margin `>= 0.0`)
- **Rare Failures:** total `0`, upper `0.3838`, gate pass `true`
- **Raw Empirical Decision (`worth_advancing` on deterministic stub reader):** `false`

## 3. Power Plan & Paid-Call Budget Bound

- **Target Joint Power:** `0.90` | **Selected Confirmation `N`:** `128` | **Achieved:** `true`
- **Stated Power Alternative (protocol.md §4):** S=`6.0`, G=`4.5`, R=`2.0`, HealthyDrop=`0.0`, UnsupRise=`0.0`
- **Pkg 08 Paid-Call Upper Bound (`N=128`):** `79360` total call ceiling across `27` executions/trace x `2` paired traces x `10` probes (`MaxInputTokens=4096`, `MaxOutputTokens=1024`)
