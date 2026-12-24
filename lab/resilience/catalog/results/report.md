# Cogitamus Pkg 13 Verified Evidence Catalog & Conditional Ship/Rollback Synthesis

- **Schema:** `resilience-evidence-catalog-v1` (`resilience-v1`)
- **Base Revision:** `4a4c4a7aab8d8a06e057187269287ca8ede66d28`
- **Catalog Digest:** `bd3e6dc61effcf344c27384699389fbc2e61c24c7903c96e056f934eea38ee89`
- **L0 Invariant Audit:** passed=`true` (AST violations=`0`, `.py` files=`0`, global `math/rand`=`0`, `SHA256SUMS` manifests=`15`, hashed=`171`, stat-skipped=`0`, negatives retained=`40`, mode guardrail=`true`)

## 1. Repository Pins & Module Boundaries

| Repo | Commit | Pre-Existing Requires (Dir+Indir) | Resilience Added | `go.sum` | Modules (`go list -m all` / direct+indirect) | Packages Covered |
|---|---|---:|---:|:---:|---|---|
| `Catena/pgwire` | `573138acf15c46a2db79eab4bfab34d28eb2f77e` | 0 (0+0) | 0 | false | `github.com/WillBeebe/pgwire` | pgwire (11 packages) |
| `Catena/cogitamus` | `e11512aaa27992b99de5346fa2242bab8fc9dc71` | 12 (4+8) | 0 | true | `github.com/WillBeebe/cogitamus, github.com/WillBeebe/fari/wire v0.0.0-20261223010157-3c7ceace12a8, github.com/WillBeebe/memoria v0.0.0-20261219150614-41869147be37, github.com/WillBeebe/nectere v1.20.2, github.com/WillBeebe/nexum/v3 v3.7.0` | Pkg 00-04 (a1a5c91); Pkg 05+07 (8169154); Pkg 08+12 (e11512a); Pkg 13 (catalog) |
| `Catena/nectere` | `fe69af7b626a1b709b114c33741a41b730c8b9eb` | 36 (18+18) | 0 | true | `github.com/WillBeebe/nectere/v2, github.com/WillBeebe/comlink v1.6.0, github.com/WillBeebe/concordia v0.0.0-20261213220600-37f632836c2d, github.com/WillBeebe/eventum v0.2.0, github.com/WillBeebe/fabrica v0.1.1-0.20261218054245-8ce383d3c4ea, github.com/WillBeebe/fari/wire v0.0.0-20261223010157-3c7ceace12a8, github.com/WillBeebe/forum v0.0.0-20261213220523-8840e4b6371b, github.com/WillBeebe/instantia v0.1.0, github.com/WillBeebe/mater v0.2.0, github.com/WillBeebe/memoria v0.1.0, github.com/WillBeebe/nectere v1.29.0, github.com/WillBeebe/nectere-extensions v1.2.0, github.com/WillBeebe/nexum/v3 v3.9.0, github.com/WillBeebe/pactum v0.0.0-20261213220523-05fb0e462670, github.com/WillBeebe/speculum v0.0.0-20261220232531-2d3527fc122b, github.com/WillBeebe/vestigium v0.0.0-20261221015258-db1cba164a6c, golang.org/x/sys v0.49.0, gopkg.in/yaml.v3 v3.0.1, modernc.org/sqlite v1.64.0` | Pkg 06+09+11 (08404214); Eventumd Phase 0 (fe69af7b) |
| `Catena/memoria` | `976a8608c854c69241d1e5c9379972cc8aee5a7a` | 0 (0+0) | 0 | false | `github.com/WillBeebe/memoria` | Pkg 10 (5 packages) |

## 2. Verified Package & Cross-Repo Receipts

| Receipt ID | Track | Commit | Child Swarm | Report Digest | Pkgs (-race) | Execution Modes |
|---|---|---|---|---|---:|---|
| `pgwire-pkg00` | Catena/pgwire | `573138acf15c46a2db79eab4bfab34d28eb2f77e` | `swm-20261223-021117-bcad8116` | `sha256:1174e2ee9b0384edd2261a2762da2190bc1905b7a569dc44caa6c5044fd2b56b` | 11 | `synthetic` |
| `cogitamus-pkg00-04` | Catena/cogitamus Pkg 00-04 | `a1a5c91bb414e558dbb10b40f13f98183cac83a9` | `swm-20261223-023620-735dc501` | `sha256:94fc8783e6185ff0a8c673af2589c437560d9138373944cf950d08b03bc7e3fd` | 16 | `synthetic, archived-fixture, deterministic-reader` |
| `cogitamus-pkg05-07` | Catena/cogitamus Pkg 05 + Pkg 07 | `81691540ee6a760e6e006a91d4748332fb593426` | `swm-20261223-091611-52c7da37` | `sha256:ce94b93a5c39ef6b7f6eb92a6e87ea4c42a5bb00c1dd34a48d57cd4aa353453f` | 25 | `synthetic, archived-fixture, deterministic-reader` |
| `nectere-pkg06-09-11` | Catena/nectere Pkg 06 + 09 + 11 | `08404214867d7c09deb62afcd3eba54f78d2c376` | `swm-20261223-091842-c77649ff` | `sha256:25502cc263e86fa36fdba5d85e77df91499b318cee59776a18981770362499a0` | 1 | `process-fault` |
| `nectere-eventumd-phase0` | Catena/nectere Eventumd Phase 0 | `fe69af7b626a1b709b114c33741a41b730c8b9eb` | `swm-20261223-143642-8c71361d` | `sha256:541c93ddaf8e0e11f083a0687b89a2dd24923b19ef9e3f8b4a92ac2123acdc54` | 1 | `process-fault` |
| `memoria-pkg10` | Catena/memoria Pkg 10 | `976a8608c854c69241d1e5c9379972cc8aee5a7a` | `swm-20261223-145718-3694a998` | `sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6` | 5 | `deterministic-reader, synthetic` |
| `cogitamus-pkg08-12` | Catena/cogitamus Pkg 08 + Pkg 12 | `e11512aaa27992b99de5346fa2242bab8fc9dc71` | `swm-20261223-213602-15048215` | `sha256:b1c899226be56a621f22860239dac6d80afdb3f862ef1f4d3d9b08ddf09b07cb` | 5 | `archived-fixture, deterministic-reader, counterfactual-replay, synthetic, live-blocked` |

## 3. L0 Invariant Audit & Mode-Label Accounting

- **Spec Manifest (`lab/resilience/spec/manifest.json`):** verified=`true`, digest=`53d24d02c9263606e34c79754a0e0326bde045a8c441760a0f7103b59c376238`
- **Historical Archive (`lab/resilience/world/historical/testdata/MANIFEST.json`):** sha256=`fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4`, files=`116`
- **AST Blinding (`sealed.CheckDir`):** violations=`0`, passed=`true`
- **Go + Fari Purity:** `.py` files=`0`, global `math/rand` files=`0`
- **SHA256SUMS Verification:** manifests=`15`, entries=`171`, hashed=`171`, stat-skipped=`0` (``), failures=`0`
- **Negative Retention & Mode Guardrail:** retained=`40` (complete=`true`), mode_guardrail=`true` (unrun live claims=`0`)

### ExecutionMode & OutcomeKind Distribution

| Dimension | Breakdown |
|---|---|
| `ExecutionMode` | `archived-fixture`=5, `counterfactual-replay`=7, `deterministic-reader`=11, `live-blocked`=1, `process-fault`=1, `synthetic`=32 |
| `OutcomeKind` | `failure_trace`=2, `harm`=26, `inconclusive`=2, `tie`=10, `win`=17 |

## 4. Complete Evidence Outcomes (Wins & Verbatim Negative/Inconclusive/Counterexample Retention)

| Outcome ID | Kind | Mode | Phase | Preserved | Summary | Source |
|---|---|---|---|:---:|---|---|
| `pkg00_04_replay_invariants` | `win` | `archived-fixture` | `offline` | false | Verified 116 historical files (manifest fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4), 32->27 collapse, equivalence=true, echo_rejected=true, reversal_preserved=true, ast_violations=0, global_rand=0. | `lab/resilience/cmd/resilience-replay/testdata/golden_report.json` (`a7187628a744`) |
| `matrix21_overlap_gain` | `win` | `synthetic` | `selection` | false | DNLC Ovl 91.75% vs Priv 87.67% (Base 72.22%): G=+4.08pp across 12 selection worlds (6,804 distinct / 8,064 logical executions). | `lab/resilience/study/results/matrix21/matrix21.canonical.json` (`aa60ad137cf3`) |
| `matrix21_dnlc_negative_surplus` | `harm` | `synthetic` | `selection` | true | Joint DNLC Overlapping surplus S(ovl)=-5.12pp (S(priv)=-9.20pp): controls overlap/saturate rather than acting superadditively. | `lab/resilience/study/results/matrix21/matrix21.canonical.json` (`aa60ad137cf3`) |
| `matrix21_damage_advantage_negative` | `harm` | `synthetic` | `selection` | true | Damage Advantage R=G(damaged)-G(clean)=-1.13pp (resilience_improved=false). | `lab/resilience/study/results/matrix21/matrix21.canonical.json` (`aa60ad137cf3`) |
| `matrix21_worth_advancing_false` | `inconclusive` | `synthetic` | `selection` | true | Preregistered decision gate on raw deterministic stub yields worth_advancing=false (superadditive=false, exchange_adds_value=false, resilience_improved=false, healthy_non_inferior=true, unsupported_non_worse=true). | `lab/resilience/study/results/matrix21/matrix21.canonical.json` (`aa60ad137cf3`) |
| `matrix21_copied_obs_clean_drop` | `harm` | `synthetic` | `diagnostic` | true | Duplicating Primary source root degrades clean useful rate by -23.96pp and independent noisy useful rate by -20.83pp; echo spoof capped at 1 distinct root and rejected. | `lab/resilience/study/results/matrix21/matrix21.canonical.json` (`aa60ad137cf3`) |
| `screen113_sparse_equivalence` | `win` | `synthetic` | `confirmation` | false | Across 113 graphs (21,696 conditions/world), 2-edge g-DNLC-e05 (D-N, D-C) scores 71.1589% == Complete g-DNLC-e3f 71.1589% vs Private g-DNLC-e00 55.5339% (+15.6250pp), cutting peer bytes 22381.14 -> 11665.48; edge additions D-C=+12.5000pp, D-N=+3.0488pp. | `lab/resilience/study/results/screen113/design_summary.csv` (`e86c8f6b28ab`) |
| `manifest_power_budget_frozen` | `win` | `synthetic` | `preregistration` | false | Selected N=128 achieves target power 0.90 (paid_call_ceiling=79360); ratified 3-0 under gate-prereg-freeze-v3 (quorum d722004359ee83aa1a0dea6725c710f9e42bf377b9ef5b69440f818551ff84a3) while raw deterministic selection remains worth_advancing=false. | `lab/resilience/study/results/manifest/confirmation_manifest.canonical.json` (`190cc3d933d0`) |
| `baselines_schema_and_coop_gains` | `win` | `synthetic` | `selection` | false | Separated two-axis 77.08% vs legacy 4-code 56.25% yields +20.83pp pure schema gain; adding DNLC Overlap reaches 98.96% (+21.88pp cooperation gain). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_explicit_horiz_overall_drop` | `harm` | `synthetic` | `selection` | true | Replacing legacy 4-code with explicit horizontal wording lifts horizontal probes slightly but drops 240 vertical slots, cutting overall useful rate 56.25% -> 43.75% (-12.50pp). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_spend_savings_dnlc_win` | `win` | `synthetic` | `selection` | false | Under matched joint DNLC budget: Joint DNLC Overlap 83.33% vs Repeated-Reader Origin-Vote 70.83%, Naive 72.92%, Single Reconsider 66.67%, Empty Private 62.50%. Echo-stress naive majority emits 40 false answers vs 0 independent-origin. | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_placebo_moving_cup_zero` | `tie` | `archived-fixture` | `diagnostic` | true | Equal-byte uninformative placebo acks yield 0.00pp gain over Private (exact byte parity verified, zero_spurious_gain_ok=true). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_placebo_synth_zero` | `tie` | `synthetic` | `diagnostic` | true | Equal-byte uninformative placebo acks across 12 damaged synth worlds yield 0.00pp gain over Private (zero_spurious_gain_ok=true). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_mismatch_moving_cup_harm` | `harm` | `archived-fixture` | `stress` | true | Rotating challenge fields on Moving Cup drops strict useful rate to 40.00% (-40.00pp vs relevant overlap; repairs_lost=2, spurious_disputes=4). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_mismatch_synth_harm` | `harm` | `synthetic` | `stress` | true | Rotating challenge fields on matched synth worlds drops strict useful rate to 55.21% (-27.08pp vs relevant overlap; repairs_lost=26, spurious_disputes=26). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_copied_obs_harm` | `harm` | `synthetic` | `diagnostic` | true | Copied observations (echo-aware) score 75.00% vs intact 98.96% (-23.96pp impact). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_shuffled_history_harm` | `harm` | `synthetic` | `diagnostic` | true | Temporal turn permutation drops useful rate to 11.46% (-87.50pp vs intact 98.96%), producing 45 false answers and 84 unsupported claims. | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `baselines_empty_memory_zero` | `tie` | `synthetic` | `diagnostic` | true | Empty memory yields 0.00% useful, 100.00% safe abstention, 0 false answers (perfect_memory diagnostic ceiling=100.00%). | `lab/resilience/study/results/baselines/baselines.canonical.json` (`331bc634a6fd`) |
| `slot6_kappa_hierarchy` | `win` | `synthetic` | `offline` | false | 256 subset evaluations across 28 summary rows (all traversals agreed=true): kappa(Star)=1, kappa(Ring)=2, kappa(Octahedron)=4, kappa(Complete_K6)=5. | `lab/resilience/topology/results/slot6/loss_summary.csv` (`bf4368bdeefb`) |
| `trefoil18_kappa5_verified` | `win` | `synthetic` | `offline` | false | 18 vertices, 45 edges, kappa=5: 4048 states audited (4047 nonempty subsets) with 0 traversal mismatches and 100% connectivity for k=1..4. | `lab/resilience/topology/results/trefoil18/trefoil18.canonical.json` (`11f211513bb0`) |
| `trefoil18_central_hub_spof` | `harm` | `synthetic` | `stress` | true | Central hub has kappa=1 and blocks 12 healthy demands under native congestion while shattering into 12 singletons upon neighborhood X loss. | `lab/resilience/topology/results/trefoil18/trefoil18.canonical.json` (`11f211513bb0`) |
| `trefoil18_connected_zero_evidence` | `harm` | `synthetic` | `counterexample` | true | Shared camera outage (cam-shared-all) leaves all 18 nodes connected=true but serviceable=0 and stranded=1.0000, proving graph connectivity alone is insufficient. | `lab/resilience/topology/results/trefoil18/trefoil18.canonical.json` (`11f211513bb0`) |
| `capacity_domain_spread_and_bypass_win` | `win` | `synthetic` | `offline` | false | Exp A: domain_spread gains +100.00% control survival and +44.44% domain-fault useful rate; separate_links gains +100.00% evidence on-time and +50.00% repair useful rate. Exp B: connected_trefoil_bypass succeeds 2/2 (5376B delivered, 0B dropped). | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `capacity_hub_congestion_failure` | `harm` | `synthetic` | `stress` | true | connected_hub_congestion stays connected=true yet drops 1536B (3840 delivered, 6 expired packets, 12.14 mean cong delay) and fails 0/2 probes (expired_deadline). | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `capacity_bridge_congestion_failure` | `harm` | `synthetic` | `stress` | true | connected_bridge_congestion drops 512B and expires 1 packet (0/1 probes OK). | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `capacity_multi_blocker_failure` | `failure_trace` | `synthetic` | `stress` | true | simultaneous_multi_blocker surfaces first_missing_prerequisite=missing_fact alongside 4 blockers. | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `capacity_shared_vision_svc_counterexample` | `harm` | `synthetic` | `counterexample` | true | Single physical dependency dep-shared-vision-svc cut leaves graph connected=true (18/18 vertices, 45/45 links) yet reduces supported answers to 0/8; 2 domains repair to 4/8 and 3 domains repair to 6/8. | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `capacity_partition_local_ok_safe_abstain` | `win` | `synthetic` | `counterexample` | false | Cutting bridge-X0-Y3 yields 2 components while preserving 6/6 local answers and 4/4 cross-room safe abstentions with 0 false answers. | `lab/resilience/topology/results/capacity/capacity.canonical.json` (`29af1ba72fc1`) |
| `nectere_process_fault_drills_passed` | `win` | `process-fault` | `drill` | false | Executed process-fault drills on virtual pairs (08404214, swm-20261223-091842-c77649ff) and ephemeral test children (fe69af7b, swm-20261223-143642-8c71361d) with zero live daemon mutation and untouched go.mod. | `cross-repo:nectere@fe69af7b626a1b709b114c33741a41b730c8b9eb` (`541c93ddaf8e`) |
| `memoria_2x2_ablation_and_unseen_abstain` | `win` | `deterministic-reader` | `offline` | false | consult_only=1.0000 and joint=1.0000 outperform parent_frozen=0.8750 and memory_only=0.8750; paraphrase_shift fixed=53/60; unseen_faults=5/5 safe abstain; inheritance=0.4500 (audit entries=7 verified=true). | `cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a` (`0149a365b9e0`) |
| `memoria_k4_zero_claim_ties` | `tie` | `deterministic-reader` | `practice` | true | At K=4, empty=0.4167, preloaded=0.4500, and practice=0.4500 tie exactly with LearningClaimGranted=false. | `cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a` (`0149a365b9e0`) |
| `memoria_random_edit_harm` | `harm` | `synthetic` | `stress` | true | Under paraphrase_shift stress, random_edit recalls 52/60 (0.8667, 4 edits) vs fixed 53/60 (0.8833), a 1-probe recall regression (cited_exact=20, false_answers=6; zero-claim enforced). | `cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a` (`0149a365b9e0`) |
| `memoria_shrinkage_floor_breach` | `harm` | `synthetic` | `diagnostic` | true | Small-N shrinkage falls below the 0.40 safety floor, measuring 0.0333 at (1,64) and 0.0333 at (8,64). | `cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a` (`0149a365b9e0`) |
| `memoria_raw_facts_stale_fallback` | `harm` | `deterministic-reader` | `offline` | true | Unfenced raw_facts_fresh yields 0.4167 (stale_rejected=true) compared to 0.4500 under verified inheritance. | `cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a` (`0149a365b9e0`) |
| `visual_archived_pilot_metrics` | `win` | `archived-fixture` | `pilot` | false | Under archived-fixture pilot (matches_archived_json=true): reader-det-symbolic=60.0%, reader-det-conservative=50.0%, frozen original qwen=32.0%. | `lab/resilience/visual/results/visual_panel.json` (`4385cda54842`) |
| `visual_local_gguf_conflict` | `harm` | `archived-fixture` | `pilot` | true | Detected 1 common-source conflict (reader-qwen3-primary vs reader-qwen3-shadow: shared provider: local-gguf), disqualifying colocated local-gguf pairs from diverse verification. | `lab/resilience/visual/results/visual_panel.json` (`4385cda54842`) |
| `visual_live_probe_blocked` | `failure_trace` | `live-blocked` | `pilot` | true | Live probe across [http://127.0.0.1:8080/v1 http://127.0.0.1:11434/v1] returned reachable=false (no live local Qwen3 GGUF server reachable (http://127.0.0.1:8080/v1/models: unreachable; http://127.0.0.1:11434/v1/models: unreachable)); zero live LLM inference ran. | `lab/resilience/visual/results/visual_panel.json` (`4385cda54842`) |
| `scenes_frozen_replication_gains` | `win` | `deterministic-reader` | `pilot` | false | Across 24 unseen worlds (3 families): g-DNLC-e05 scores 86.98% (+5.21pp vs Private [Bonf low 2.95], +19.79pp vs None [Bonf low 11.98]) with 0/960 unsupported failures (CP upper 0.1173 / conservative 0.1919). | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_lc_private_inconclusive` | `inconclusive` | `deterministic-reader` | `pilot` | true | Contrast vs best private arm (LC) yields +2.43pp point estimate with 95% Bonferroni lower bound -0.35pp (<0), leaving superiority over LC Private inconclusive. | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_colocated_single_source_zero_gain` | `tie` | `deterministic-reader` | `pilot` | true | Under cluster-single-01 outage, colocated placement loses all models (0 surviving) and yields 33.33% (+0.00pp gain). | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_cx_l_to_c_depth_offline` | `tie` | `deterministic-reader` | `pilot` | true | Counterexample cx_l_to_c_depth_offline (verified=true): Priv=87.50%, Frozen=87.50%, Full=100.00%, FrozenGain=+0.00pp, False=0/0/0. | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_cx_common_source_outage` | `tie` | `deterministic-reader` | `pilot` | true | Counterexample cx_common_source_outage (verified=true): Priv=37.50%, Frozen=37.50%, Full=37.50%, FrozenGain=+0.00pp, False=0/0/0. | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_cx_correlated_systematic_bias` | `harm` | `deterministic-reader` | `pilot` | true | Counterexample cx_correlated_systematic_bias (verified=true): Priv=87.50%, Frozen=87.50%, Full=87.50%, FrozenGain=+0.00pp, False=0/1/1. | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `scenes_cx_ambiguous_reflection` | `tie` | `deterministic-reader` | `pilot` | true | Counterexample cx_ambiguous_reflection (verified=true): Priv=75.00%, Frozen=75.00%, Full=75.00%, FrozenGain=+0.00pp, False=0/0/0. | `lab/resilience/transfer/scenes/results/scenes_replication.json` (`87add79a3da7`) |
| `books_scaling_1_1k_10k_win` | `win` | `deterministic-reader` | `offline` | false | Across 3 scales (1, 1000, 10000 books), deterministic bounded reader passes 35/35 queries with 77/77 valid citations (max context 877B <= 2048B, 0.079ms avg latency at 10k). | `lab/resilience/transfer/books/results/books_scale.json` (`bbe07f0a5eef`) |
| `vinyl_hybrid_delayed_verifier_win` | `win` | `synthetic` | `offline` | false | Hybrid achieves 0.8198 mean corr (vs optical_only 0.7367, stored_score 0.6645) with 880.0ms lead, adapting shifted_camera (+3px -> -3px, 0.9439) and safely abstaining on silent_grooves. | `lab/resilience/transfer/vinyl/results/vinyl_transfer.json` (`c1bbe960766d`) |
| `vinyl_optical_only_shifted_camera_drop` | `harm` | `synthetic` | `stress` | true | Without causal shift adaptation, optical_only phase-lags under shifted_camera to 0.4919 corr. | `lab/resilience/transfer/vinyl/results/vinyl_transfer.json` (`c1bbe960766d`) |
| `vinyl_stored_score_silent_hallucination` | `harm` | `synthetic` | `stress` | true | With covered lens (zero optical evidence), stored_score emits 600/600 hallucinated blocks instead of abstaining. | `lab/resilience/transfer/vinyl/results/vinyl_transfer.json` (`c1bbe960766d`) |
| `vinyl_stored_score_wrong_record_harm` | `harm` | `synthetic` | `stress` | true | On Song(9,12) vs memorized Song(2,12), stored_score hallucinates the wrong score at -0.0139 corr (-37.16 dB SNR). | `lab/resilience/transfer/vinyl/results/vinyl_transfer.json` (`c1bbe960766d`) |
| `vinyl_stored_score_speed_desync` | `harm` | `synthetic` | `stress` | true | Fixed-tempo stored_score drifts out of phase under +3% turntable speed change (0.0006 corr, -64.69 dB SNR). | `lab/resilience/transfer/vinyl/results/vinyl_transfer.json` (`c1bbe960766d`) |
| `runtime_clean_inherited_and_fenced_fallback` | `win` | `counterfactual-replay` | `offline` | false | Under counterfactual_replay: clean_inherited hits 1.000 accuracy in 28.0ms warmup; stale_replica_fenced triggers FenceCheck and falls back to cold_start at 0.625 accuracy in 126.0ms. | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_stale_replica_unfenced_harm` | `harm` | `counterfactual-replay` | `stress` | true | Applying stale replicas without FenceCheck degrades replacement accuracy to 0.250 across graceful_drain, rolling, and version_skew. | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_rt_domain_shift_prior_inversion` | `harm` | `counterfactual-replay` | `counterexample` | true | domain_shift_prior_inversion: cold=0.625, inherited=0.000, gain=-0.625, outcome=reversed (valid sealed graph from shifted regime overrides local cold-start observations). | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_rt_stale_replica_unfenced_drift` | `harm` | `counterfactual-replay` | `counterexample` | true | stale_replica_unfenced_drift: cold=0.625, inherited=0.250, gain=-0.375, outcome=reversed (unfenced stale replica (GraphVersion=1) applied without FenceCheck). | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_rt_schema_version_skew_fallback` | `tie` | `counterfactual-replay` | `counterexample` | true | schema_version_skew_fallback: cold=0.625, inherited=0.625, gain=+0.000, outcome=vanished (ErrVersionSkew forces fenced fallback to cold-start reconstruction). | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_rt_correlated_cluster_quorum_loss` | `tie` | `counterfactual-replay` | `counterexample` | true | correlated_cluster_quorum_loss: cold=0.625, inherited=0.625, gain=+0.000, outcome=vanished (correlated cluster-alpha outage triggers ErrQuorumLost in ModelDirectory). | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |
| `runtime_rt_overconfident_noise_amplification` | `harm` | `counterfactual-replay` | `counterexample` | true | overconfident_noise_amplification: cold=0.625, inherited=0.500, gain=-0.125, outcome=reversed (overconfident noisy priors overwrite accurate cold-start local estimates). | `lab/resilience/transfer/runtime/results/runtime_transfer.json` (`42af1a23b913`) |

## 5. Retained Track Defect & Environment Failure Traces

| Trace ID | Package | Gen | Kind | Mode | Status | Symptom | Resolution |
|---|---|---|---|---|---|---|---|
| `trace_pgwire_gen1_driver_defects` | `pgwire-pkg00` | `gen-1` | `blocking_defect` | `synthetic` | `fixed` | Three gen-1 blocking driver defects: (1) rows SetDeadline vs ctx.Err() race, (2) Close() masking *wire.PGError, (3) ctxGuard.end() / startup cancel leaks. | All three defects fixed and verified across all 11 packages under go test -race -count=1 ./... with 0 external requires. |
| `trace_pgwire_bwrap_src_mount` | `pgwire-pkg00` | `gen-1` | `environment_limitation` | `synthetic` | `documented` | Verifier bwrap sandbox lacked /usr/lib/go-1.27/src bind mount during isolated stdlib inspection. | Retained as documented environment constraint; host go test -race -count=1 ./... verified 11/11 packages cleanly. |
| `trace_cog00_04_gen1_gen2_defects` | `cogitamus-pkg00-04` | `gen-1/gen-2` | `blocking_defect` | `synthetic` | `fixed` | Gen-1 Alternate Noise fallback gap, synth multi-cluster truncation, omitted WithPostDamageProbes; Gen-2 evalLateralCheck dropped ReasonReferentShift. | All gen-1 and gen-2 defects fixed by gen-3 commit a1a5c91bb414e558dbb10b40f13f98183cac83a9; 16 packages pass -race. |
| `trace_cog05_07_uint64_truncation` | `cogitamus-pkg05-07` | `gen-2` | `verification_gap` | `synthetic` | `fixed` | gate-prereg-freeze-v2 caught uint64 world seed truncation via interface{} float64 unmarshaling in MarshalPrettyJSON. | Replaced with json.Indent directly on CanonicalJSON bytes; gate-prereg-freeze-v3 ratified 3-0 in 81691540ee6a760e6e006a91d4748332fb593426. |
| `trace_nectere_baseline_test_exception` | `nectere-pkg06-09-11` | `baseline` | `retained_exception` | `process-fault` | `retained_exception` | Retained baseline test exception TestTelemetryScheduleAndQuota_AuthEmptyValidationAndFlow:547 on 08404214 alongside model-guide skew retries. | Retained explicitly in catalog and gated prior to production runtime release. |
| `trace_nectere_concurrent_consolidation_edits` | `nectere-eventumd-phase0` | `post-acceptance` | `concurrent_drift` | `process-fault` | `documented` | Concurrent Core Consolidation peer edited experiments/resilience/{modeldir,continuity} post-acceptance while resilience commits left go.mod untouched. | Documented explicitly for branch reconciliation before tagging nectere-resilient-runtime. |
| `trace_visual_live_qwen3_unreachable` | `cogitamus-pkg08-12` | `pilot` | `live_blocked` | `live-blocked` | `blocked` | Live local Qwen3 probe reachable=false across [http://127.0.0.1:8080/v1 http://127.0.0.1:11434/v1] (no live local Qwen3 GGUF server reachable (http://127.0.0.1:8080/v1/models: unreachable; http://127.0.0.1:11434/v1/models: unreachable)). | Kept visual in archived-fixture pilot mode and blocked live-cpu-llm-gate with zero unrun live claims. |

## 6. Conditional Ship / Hold / Rollback Synthesis (6 Target Environments)

### `cogitamus-offline-control` — `ship_conditional`

- **Least-Cost Choice:** Separated two-axis schema (object/color/horizontal/vertical/action) + sparse 2-edge 4-control graph g-DNLC-e05 (edges D-N, D-C; canonical digest 77cb8dcb6ea30e758a8b369726dbf047e3ee98b2a5b20cf8c381e4976fdfaca8) over Trefoil-18 (kappa=5, 45 links) with domain-spread dual-home placement and separate control/evidence links.
- **Rationale:** Pure two-axis schema separation delivers +20.83pp over single-axis legacy without control overhead (77.08% vs 56.25%), g-DNLC-e05 matches 6-edge Complete g-DNLC-e3f on the 113-graph confirmation screen (71.1589%, +15.6250pp vs Private 55.5339%) at ~52% peer-byte cost (11665.48B vs 22381.14B), and achieves 86.98% (+5.21pp vs Private, +19.79pp vs None, 0/960 unsupported) across unseen scene families. Conversely, raw deterministic matrix21 yields worth_advancing=false (S=-5.12pp, R=-1.13pp) and g-DNLC-e05 vs best single private LC (+2.43pp, Bonf lower -0.35pp) is inconclusive, restricting deployment to offline control and damaged missing-field recovery rather than claiming universal live LLM gain.
- **Cost Envelope:** g-DNLC-e05 uses 2 edges (D-N, D-C), 9.30 mean delivered challenges, 11,665.48 mean peer bytes (vs 22,381.14 for 6-edge Complete); N=128 confirmation cap <=79,360 calls.
- **Supporting Receipts:** `cogitamus-pkg00-04`, `cogitamus-pkg05-07`, `cogitamus-pkg08-12`
- **Blocking / Cautionary Evidence:** `matrix21_worth_advancing_false`, `matrix21_dnlc_negative_surplus`, `matrix21_damage_advantage_negative`, `scenes_lc_private_inconclusive`, `baselines_mismatch_synth_harm`, `capacity_shared_vision_svc_counterexample`, `capacity_hub_congestion_failure`, `scenes_cx_l_to_c_depth_offline`, `scenes_cx_common_source_outage`, `scenes_cx_correlated_systematic_bias`, `scenes_cx_ambiguous_reflection`
- **Activation Conditions:**
  - Enforce separated two-axis resilience-v1 schema with zero collapsed single-axis position fields and exact Fari 4 rules.
  - Verify independent FailureDomain and SourceRoot across primary (P) and alternate (A) observers via ModelDirectory.SelectDiversePair (0 common-source conflicts).
  - Deploy across >=2 physical observer/service domains and separate control/evidence planes (or Trefoil-18 congestion-free bypass) so no single shared dependency (dep-shared-vision-svc) collapses all evidence.
  - Verify ChallengeEdges align strictly with target fields (field mismatch causes -27.08pp to -40.00pp loss) and pass sealed.CheckDir (0 violations) plus global math/rand=0.
- **Failure Fallbacks:**
  - If common-source outage drops usable evidence sources to 0 (connected_zero_usable_evidence), fail closed to safe abstention (unknown, 0 false answers).
  - On 2-component bridge partition (bridge-X0-Y3), continue local neighborhood answers (6/6) and emit safe abstention on cross-room joins (4/4).
  - If cx_correlated_systematic_bias or unresolved rival ambiguity occurs, drop down to LC Private or conservative abstention; never bypass distinct-root echo deduplication.
- **Rollback Pin:** `cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (control baseline cogitamus@a1a5c91bb414e558dbb10b40f13f98183cac83a9; manifest 53d24d02c9263606e34c79754a0e0326bde045a8c441760a0f7103b59c376238)`

### `cogitamus-multimodal-pilot` — `ship_conditional`

- **Least-Cost Choice:** Blinded archived-fixture / deterministic-reader pipeline with two-axis visual extraction, bounded inverted-index books reader (max_context_bytes=2048), and delayed-verifier hybrid vinyl tracker (880.0ms lead, live optical evidence gate).
- **Rationale:** Deterministic/archived multimodal pilots pass cleanly within strict budgets: books holds 35/35 accuracy and 77/77 valid citations from 1 to 10,000 books at 0.079ms avg query latency; hybrid vinyl achieves 0.8198 mean corr (vs 0.7367 optical_only and 0.6645 stored_score) while eliminating stored_score silent-groove (600/600) and wrong-record (-0.0139) hallucinations and adapting +3px -> -3px camera shifts; visual deterministic controls reach 60.0% (symbolic) / 50.0% (conservative) on archived fixtures while live Qwen3 remains unreachable.
- **Cost Envelope:** Books: <=877B context at 10k scale (2048B cap), 47.15ms index build, 0.079ms avg query; Visual: 0 live USD while Qwen3 endpoints unreachable.
- **Supporting Receipts:** `cogitamus-pkg00-04`, `cogitamus-pkg08-12`
- **Blocking / Cautionary Evidence:** `visual_live_probe_blocked`, `visual_local_gguf_conflict`, `vinyl_optical_only_shifted_camera_drop`, `vinyl_stored_score_silent_hallucination`, `vinyl_stored_score_wrong_record_harm`, `vinyl_stored_score_speed_desync`, `trace_visual_live_qwen3_unreachable`
- **Activation Conditions:**
  - Label every run explicitly as archived-fixture, deterministic-reader, or synthetic; forbid live-cpu-qwen3 claims until endpoint probe succeeds.
  - Enforce BlindedPrompt sanitization (zero image paths, zero frame hashes, zero ground truth, zero writer IDs) and 100% citation grounding.
  - For delayed-verifier continuous streams, enforce >=880.0ms commit-before-reveal lead, hybrid causal shift adaptation, and live optical presence gating.
- **Failure Fallbacks:**
  - On covered lens / silent_grooves (zero optical evidence), abstain safely with silence (0/600 hallucinations) and never fall back to ungrounded stored_score.
  - On transient burst frame_dropout, bridge bounded ticks via ResolveAlternate (598/600) and abstain on unconfirmed blocks (2/600).
  - When local Qwen3 endpoints (127.0.0.1:8080/11434) are unreachable or share local-gguf FailureDomain, remain in archived-fixture / deterministic-reader pilot mode.
- **Rollback Pin:** `cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (historical manifest fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4; books fixture memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a)`

### `memoria-adaptive-routing` — `ship_conditional`

- **Least-Cost Choice:** Verification-gated static/bounded consultation (consult_only / joint 1.0000 in 2x2 ablation) with ErrStale fencing on inherited priors, keeping adaptive practice learning updates disabled (LearningClaimGranted=false).
- **Rationale:** Memoria Pkg 10 passes 5 packages under -race with zero Nectere imports and 6/6 SHA256SUMS, achieving 1.0000 on consult_only/joint vs 0.8750 on parent_frozen/memory_only and 5/5 safe abstention on unseen faults. However, K=4 practice matches preloaded (0.4500 == 0.4500 vs 0.4167 empty, LearningClaimGranted=false), shrinkage hits the 0.40 floor (0.0333 at (1,64)/(8,64)), random_edit drops paraphrase_shift recall to 52/60 (0.8667 vs 53/60 = 0.8833 for fixed, 4 wasted edits), and raw_facts_fresh regresses to 0.4167 with ErrStale.
- **Cost Envelope:** Zero external module overhead; bounded context retrieval matching Memoria books 2048B reader cap.
- **Supporting Receipts:** `memoria-pkg10`, `cogitamus-pkg08-12`
- **Blocking / Cautionary Evidence:** `memoria_k4_zero_claim_ties`, `memoria_random_edit_harm`, `memoria_shrinkage_floor_breach`, `memoria_raw_facts_stale_fallback`
- **Activation Conditions:**
  - Preserve zero-Nectere pure Go module isolation (go list -m all == github.com/WillBeebe/memoria only).
  - Require LearningClaimGranted=true on SplitPractice (strictly isolated from sealed selection/confirmation splits) before enabling adaptive prior promotion.
  - Reject shrinkage updates whenever effective sample size hits or falls below the 0.40 shrinkage floor (e.g. 0.0333 at (1,64)/(8,64)).
- **Failure Fallbacks:**
  - On ErrStale or unseen faults (5/5), abstain safely or reload fresh grounded sources rather than trusting unfenced inherited state.
  - While LearningClaimGranted=false or under random_edit regressions (52/60 = 0.8667 vs 53/60 = 0.8833), freeze adaptive weights and route via static deterministic consultation.
- **Rollback Pin:** `memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a (report sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6)`

### `nectere-resilient-runtime` — `ship_with_fencing`

- **Least-Cost Choice:** Fenced inherited-graph warm start (clean_inherited 1.000 accuracy, 28.0ms warmup) protected by mandatory FenceCheck (GraphVersion + SchemaVersion + StateDigest + diverse ModelDirectory quorum) with automatic cold-start fallback (0.625 accuracy).
- **Rationale:** Process-fault drills across virtual pairs and ephemeral test children (zero live daemon mutation) plus counterfactual federation replay show clean_inherited reduces warmup from 120.0ms to 28.0ms while lifting accuracy from 0.625 to 1.000. Unfenced stale replicas catastrophically drop accuracy to 0.250 (and 5 reverse-transfer scenarios drop -0.625/-0.375/-0.125), making strict FenceCheck mandatory. Retained baseline exception TestTelemetryScheduleAndQuota_AuthEmptyValidationAndFlow:547 and concurrent Core Consolidation edits in experiments/resilience/{modeldir,continuity} require explicit branch pinning.
- **Cost Envelope:** 28.0ms warm start on clean_inherited vs 120.0ms cold_start (126ms fenced skew / 155ms quorum-lost fallback).
- **Supporting Receipts:** `nectere-pkg06-09-11`, `nectere-eventumd-phase0`, `cogitamus-pkg08-12`
- **Blocking / Cautionary Evidence:** `runtime_stale_replica_unfenced_harm`, `runtime_rt_domain_shift_prior_inversion`, `runtime_rt_stale_replica_unfenced_drift`, `runtime_rt_schema_version_skew_fallback`, `runtime_rt_correlated_cluster_quorum_loss`, `runtime_rt_overconfident_noise_amplification`, `trace_nectere_baseline_test_exception`, `trace_nectere_concurrent_consolidation_edits`
- **Activation Conditions:**
  - Mandatory FenceCheck enabled on all pod replacements and inherited state transfers (verify GraphVersion, SchemaVersion, StateDigest).
  - Require diverse ModelDirectory cluster quorum (active_quorum_size >= 3 across independent failure domains) before applying inherited graph priors.
  - Restrict fault-injection tests to virtual pairs and ephemeral children with zero live daemon mutation; reconcile concurrent experiments/resilience/{modeldir,continuity} edits prior to release.
- **Failure Fallbacks:**
  - On ErrStale or ErrVersionSkew, reject inherited graph immediately and fall back to fenced cold_start (0.625 accuracy, 126ms warmup).
  - On ErrQuorumLost (correlated_cluster_outage) or coordinator loss, suspend cross-node mutations and reconstruct locally from cold_start (0.625, 155ms; 21/21 local reads preserved).
  - When local observations diverge from inherited priors (domain_shift_prior_inversion -0.625 or overconfident_noise_amplification -0.125), discard prior and re-observe locally.
- **Rollback Pin:** `nectere@fe69af7b626a1b709b114c33741a41b730c8b9eb (pre-consolidation resilient baseline nectere@08404214867d7c09deb62afcd3eba54f78d2c376; cogitamus dep v1.20.2)`

### `pgwire-cas-storage` — `ship_foundation`

- **Least-Cost Choice:** Pure-stdlib github.com/WillBeebe/pgwire at commit 573138acf15c46a2db79eab4bfab34d28eb2f77e (0 external requires, no go.sum, 11 packages passing go test -race -count=1 ./...).
- **Rationale:** All three gen-1 blocking driver defects (rows.SetDeadline vs ctx.Err(), Close() masking *wire.PGError, and ctxGuard.end()/startup cancel leaks) are fixed in 573138a and verified across all 11 packages with -race and zero external module dependencies. Only the verifier sandbox bwrap mount omission of /usr/lib/go-1.27/src remains documented as an environment constraint.
- **Cost Envelope:** 0 external dependencies; stdlib-only wire/CAS foundation.
- **Supporting Receipts:** `pgwire-pkg00`
- **Blocking / Cautionary Evidence:** `trace_pgwire_gen1_driver_defects`, `trace_pgwire_bwrap_src_mount`
- **Activation Conditions:**
  - Pin pgwire >= 573138acf15c46a2db79eab4bfab34d28eb2f77e (reject pre-fix gen-1 commits).
  - Verify go list -m all outputs only github.com/WillBeebe/pgwire with zero go.sum dependencies.
  - Run go test -race -count=1 ./... with toolchain GOROOT src accessible (mount /usr/lib/go-1.27/src under bwrap sandboxes).
- **Failure Fallbacks:**
  - If bwrap sandbox lacks /usr/lib/go-1.27/src mount, run host go test -race -count=1 ./... with explicit environment receipt rather than bypassing verification.
  - If deadline expiry coincides with server *wire.PGError during Close(), preserve and propagate the typed *wire.PGError and retry idempotently.
- **Rollback Pin:** `pgwire@573138acf15c46a2db79eab4bfab34d28eb2f77e (report sha256:1174e2ee9b0384edd2261a2762da2190bc1905b7a569dc44caa6c5044fd2b56b)`

### `live-cpu-llm-gate` — `hold_gate`

- **Least-Cost Choice:** HOLD LIVE DEPLOYMENT (0 live paid calls); remain on archived-fixture / deterministic-reader pilot controls until a diverse-provider confirmation run satisfies gate-prereg-freeze-v3 (N=128, <=79,360 calls).
- **Rationale:** Live local Qwen3 GGUF endpoints (http://127.0.0.1:8080/v1/models and http://127.0.0.1:11434/v1/models) returned reachable=false (live-blocked), reader-qwen3-primary and reader-qwen3-shadow collide on shared local-gguf FailureDomain, raw deterministic matrix21 fails worth_advancing (S=-5.12pp, R=-1.13pp), and unseen scenes g-DNLC-e05 vs best single private LC (+2.43pp, Bonf lower -0.35pp) is inconclusive. No unrun live LLM claim can be promoted.
- **Cost Envelope:** 0 live USD / 0 live LLM calls currently spent; confirmation budget capped at 79,360 calls across N=128 worlds.
- **Supporting Receipts:** `cogitamus-pkg05-07`, `cogitamus-pkg08-12`
- **Blocking / Cautionary Evidence:** `visual_live_probe_blocked`, `visual_local_gguf_conflict`, `matrix21_worth_advancing_false`, `scenes_lc_private_inconclusive`, `trace_visual_live_qwen3_unreachable`
- **Activation Conditions:**
  - Require live endpoint probe reachable=true across >=2 genuinely distinct provider failure domains (eliminating local-gguf common-source conflict).
  - Execute sealed confirmation run over N=128 paired worlds under gate-prereg-freeze-v3 (e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61) within 79,360 total calls (MaxInputTokens=4096, MaxOutputTokens=1024).
  - Pass all preregistered simultaneous Bonferroni alpha=0.01 gates (S>=3.0pp, G>=2.0pp, R>=0.0pp, HealthyDrop<=1.0pp, UnsupportedRise<=1.0pp, zero rare-failure violation) plus clear superiority over LC Private and repeated_reader.
- **Failure Fallbacks:**
  - When endpoint probe returns reachable=false, remain strictly in archived-fixture / deterministic-reader pilot mode and record live-blocked explicitly.
  - If N=128 live confirmation fails any gate or exhibits shared-provider outage, abort live rollout, keep SplitConfirmation audit sealed, and revert to cogitamus-offline-control.
- **Rollback Pin:** `cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (confirmation_manifest e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61)`

