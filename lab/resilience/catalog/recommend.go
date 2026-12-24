package catalog

import (
	"fmt"
	"slices"
)

// TargetEnvironments returns the six canonical deployment and gating
// environments covered by Pkg 13 synthesis.
func TargetEnvironments() []string {
	return []string{
		"cogitamus-offline-control",
		"cogitamus-multimodal-pilot",
		"memoria-adaptive-routing",
		"nectere-resilient-runtime",
		"pgwire-cas-storage",
		"live-cpu-llm-gate",
	}
}

// BuildRecommendations synthesizes least-cost conditional ship, hold,
// activation, fallback, and rollback pins across all six target environments
// using verified receipts, outcomes, and failure traces.
func BuildRecommendations(receipts []PackageReceipt, outcomes []OutcomeEntry, traces []FailureTrace) ([]EnvironmentRecommendation, error) {
	receiptSet := make(map[string]struct{}, len(receipts))
	for _, r := range receipts {
		receiptSet[r.ID] = struct{}{}
	}
	evidenceSet := make(map[string]struct{}, len(outcomes)+len(traces))
	for _, o := range outcomes {
		evidenceSet[o.ID] = struct{}{}
	}
	for _, t := range traces {
		evidenceSet[t.ID] = struct{}{}
	}

	recs := []EnvironmentRecommendation{
		{
			Environment:     "cogitamus-offline-control",
			Status:          "ship_conditional",
			LeastCostChoice: "Separated two-axis schema (object/color/horizontal/vertical/action) + sparse 2-edge 4-control graph g-DNLC-e05 (edges D-N, D-C; canonical digest 77cb8dcb6ea30e758a8b369726dbf047e3ee98b2a5b20cf8c381e4976fdfaca8) over Trefoil-18 (kappa=5, 45 links) with domain-spread dual-home placement and separate control/evidence links.",
			Rationale:       "Pure two-axis schema separation delivers +20.83pp over single-axis legacy without control overhead (77.08% vs 56.25%), g-DNLC-e05 matches 6-edge Complete g-DNLC-e3f on the 113-graph confirmation screen (71.1589%, +15.6250pp vs Private 55.5339%) at ~52% peer-byte cost (11665.48B vs 22381.14B), and achieves 86.98% (+5.21pp vs Private, +19.79pp vs None, 0/960 unsupported) across unseen scene families. Conversely, raw deterministic matrix21 yields worth_advancing=false (S=-5.12pp, R=-1.13pp) and g-DNLC-e05 vs best single private LC (+2.43pp, Bonf lower -0.35pp) is inconclusive, restricting deployment to offline control and damaged missing-field recovery rather than claiming universal live LLM gain.",
			SupportingReceiptIDs: []string{
				"cogitamus-pkg00-04",
				"cogitamus-pkg05-07",
				"cogitamus-pkg08-12",
			},
			BlockingEvidenceIDs: []string{
				"matrix21_worth_advancing_false",
				"matrix21_dnlc_negative_surplus",
				"matrix21_damage_advantage_negative",
				"scenes_lc_private_inconclusive",
				"baselines_mismatch_synth_harm",
				"capacity_shared_vision_svc_counterexample",
				"capacity_hub_congestion_failure",
				"scenes_cx_l_to_c_depth_offline",
				"scenes_cx_common_source_outage",
				"scenes_cx_correlated_systematic_bias",
				"scenes_cx_ambiguous_reflection",
			},
			ActivationConditions: []string{
				"Enforce separated two-axis resilience-v1 schema with zero collapsed single-axis position fields and exact Fari 4 rules.",
				"Verify independent FailureDomain and SourceRoot across primary (P) and alternate (A) observers via ModelDirectory.SelectDiversePair (0 common-source conflicts).",
				"Deploy across >=2 physical observer/service domains and separate control/evidence planes (or Trefoil-18 congestion-free bypass) so no single shared dependency (dep-shared-vision-svc) collapses all evidence.",
				"Verify ChallengeEdges align strictly with target fields (field mismatch causes -27.08pp to -40.00pp loss) and pass sealed.CheckDir (0 violations) plus global math/rand=0.",
			},
			FailureFallbacks: []string{
				"If common-source outage drops usable evidence sources to 0 (connected_zero_usable_evidence), fail closed to safe abstention (unknown, 0 false answers).",
				"On 2-component bridge partition (bridge-X0-Y3), continue local neighborhood answers (6/6) and emit safe abstention on cross-room joins (4/4).",
				"If cx_correlated_systematic_bias or unresolved rival ambiguity occurs, drop down to LC Private or conservative abstention; never bypass distinct-root echo deduplication.",
			},
			RollbackPin:  "cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (control baseline cogitamus@a1a5c91bb414e558dbb10b40f13f98183cac83a9; manifest 53d24d02c9263606e34c79754a0e0326bde045a8c441760a0f7103b59c376238)",
			CostEnvelope: "g-DNLC-e05 uses 2 edges (D-N, D-C), 9.30 mean delivered challenges, 11,665.48 mean peer bytes (vs 22,381.14 for 6-edge Complete); N=128 confirmation cap <=79,360 calls.",
		},
		{
			Environment:     "cogitamus-multimodal-pilot",
			Status:          "ship_conditional",
			LeastCostChoice: "Blinded archived-fixture / deterministic-reader pipeline with two-axis visual extraction, bounded inverted-index books reader (max_context_bytes=2048), and delayed-verifier hybrid vinyl tracker (880.0ms lead, live optical evidence gate).",
			Rationale:       "Deterministic/archived multimodal pilots pass cleanly within strict budgets: books holds 35/35 accuracy and 77/77 valid citations from 1 to 10,000 books at 0.079ms avg query latency; hybrid vinyl achieves 0.8198 mean corr (vs 0.7367 optical_only and 0.6645 stored_score) while eliminating stored_score silent-groove (600/600) and wrong-record (-0.0139) hallucinations and adapting +3px -> -3px camera shifts; visual deterministic controls reach 60.0% (symbolic) / 50.0% (conservative) on archived fixtures while live Qwen3 remains unreachable.",
			SupportingReceiptIDs: []string{
				"cogitamus-pkg00-04",
				"cogitamus-pkg08-12",
			},
			BlockingEvidenceIDs: []string{
				"visual_live_probe_blocked",
				"visual_local_gguf_conflict",
				"vinyl_optical_only_shifted_camera_drop",
				"vinyl_stored_score_silent_hallucination",
				"vinyl_stored_score_wrong_record_harm",
				"vinyl_stored_score_speed_desync",
				"trace_visual_live_qwen3_unreachable",
			},
			ActivationConditions: []string{
				"Label every run explicitly as archived-fixture, deterministic-reader, or synthetic; forbid live-cpu-qwen3 claims until endpoint probe succeeds.",
				"Enforce BlindedPrompt sanitization (zero image paths, zero frame hashes, zero ground truth, zero writer IDs) and 100% citation grounding.",
				"For delayed-verifier continuous streams, enforce >=880.0ms commit-before-reveal lead, hybrid causal shift adaptation, and live optical presence gating.",
			},
			FailureFallbacks: []string{
				"On covered lens / silent_grooves (zero optical evidence), abstain safely with silence (0/600 hallucinations) and never fall back to ungrounded stored_score.",
				"On transient burst frame_dropout, bridge bounded ticks via ResolveAlternate (598/600) and abstain on unconfirmed blocks (2/600).",
				"When local Qwen3 endpoints (127.0.0.1:8080/11434) are unreachable or share local-gguf FailureDomain, remain in archived-fixture / deterministic-reader pilot mode.",
			},
			RollbackPin:  "cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (historical manifest fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4; books fixture memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a)",
			CostEnvelope: "Books: <=877B context at 10k scale (2048B cap), 47.15ms index build, 0.079ms avg query; Visual: 0 live USD while Qwen3 endpoints unreachable.",
		},
		{
			Environment:     "memoria-adaptive-routing",
			Status:          "ship_conditional",
			LeastCostChoice: "Verification-gated static/bounded consultation (consult_only / joint 1.0000 in 2x2 ablation) with ErrStale fencing on inherited priors, keeping adaptive practice learning updates disabled (LearningClaimGranted=false).",
			Rationale:       "Memoria Pkg 10 passes 5 packages under -race with zero Nectere imports and 6/6 SHA256SUMS, achieving 1.0000 on consult_only/joint vs 0.8750 on parent_frozen/memory_only and 5/5 safe abstention on unseen faults. However, K=4 practice matches preloaded (0.4500 == 0.4500 vs 0.4167 empty, LearningClaimGranted=false), shrinkage hits the 0.40 floor (0.0333 at (1,64)/(8,64)), random_edit drops paraphrase_shift recall to 52/60 (0.8667 vs 53/60 = 0.8833 for fixed, 4 wasted edits), and raw_facts_fresh regresses to 0.4167 with ErrStale.",
			SupportingReceiptIDs: []string{
				"memoria-pkg10",
				"cogitamus-pkg08-12",
			},
			BlockingEvidenceIDs: []string{
				"memoria_k4_zero_claim_ties",
				"memoria_random_edit_harm",
				"memoria_shrinkage_floor_breach",
				"memoria_raw_facts_stale_fallback",
			},
			ActivationConditions: []string{
				"Preserve zero-Nectere pure Go module isolation (go list -m all == github.com/WillBeebe/memoria only).",
				"Require LearningClaimGranted=true on SplitPractice (strictly isolated from sealed selection/confirmation splits) before enabling adaptive prior promotion.",
				"Reject shrinkage updates whenever effective sample size hits or falls below the 0.40 shrinkage floor (e.g. 0.0333 at (1,64)/(8,64)).",
			},
			FailureFallbacks: []string{
				"On ErrStale or unseen faults (5/5), abstain safely or reload fresh grounded sources rather than trusting unfenced inherited state.",
				"While LearningClaimGranted=false or under random_edit regressions (52/60 = 0.8667 vs 53/60 = 0.8833), freeze adaptive weights and route via static deterministic consultation.",
			},
			RollbackPin:  "memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a (report sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6)",
			CostEnvelope: "Zero external module overhead; bounded context retrieval matching Memoria books 2048B reader cap.",
		},
		{
			Environment:     "nectere-resilient-runtime",
			Status:          "ship_with_fencing",
			LeastCostChoice: "Fenced inherited-graph warm start (clean_inherited 1.000 accuracy, 28.0ms warmup) protected by mandatory FenceCheck (GraphVersion + SchemaVersion + StateDigest + diverse ModelDirectory quorum) with automatic cold-start fallback (0.625 accuracy).",
			Rationale:       "Process-fault drills across virtual pairs and ephemeral test children (zero live daemon mutation) plus counterfactual federation replay show clean_inherited reduces warmup from 120.0ms to 28.0ms while lifting accuracy from 0.625 to 1.000. Unfenced stale replicas catastrophically drop accuracy to 0.250 (and 5 reverse-transfer scenarios drop -0.625/-0.375/-0.125), making strict FenceCheck mandatory. Retained baseline exception TestTelemetryScheduleAndQuota_AuthEmptyValidationAndFlow:547 and concurrent Core Consolidation edits in experiments/resilience/{modeldir,continuity} require explicit branch pinning.",
			SupportingReceiptIDs: []string{
				"nectere-pkg06-09-11",
				"nectere-eventumd-phase0",
				"cogitamus-pkg08-12",
			},
			BlockingEvidenceIDs: []string{
				"runtime_stale_replica_unfenced_harm",
				"runtime_rt_domain_shift_prior_inversion",
				"runtime_rt_stale_replica_unfenced_drift",
				"runtime_rt_schema_version_skew_fallback",
				"runtime_rt_correlated_cluster_quorum_loss",
				"runtime_rt_overconfident_noise_amplification",
				"trace_nectere_baseline_test_exception",
				"trace_nectere_concurrent_consolidation_edits",
			},
			ActivationConditions: []string{
				"Mandatory FenceCheck enabled on all pod replacements and inherited state transfers (verify GraphVersion, SchemaVersion, StateDigest).",
				"Require diverse ModelDirectory cluster quorum (active_quorum_size >= 3 across independent failure domains) before applying inherited graph priors.",
				"Restrict fault-injection tests to virtual pairs and ephemeral children with zero live daemon mutation; reconcile concurrent experiments/resilience/{modeldir,continuity} edits prior to release.",
			},
			FailureFallbacks: []string{
				"On ErrStale or ErrVersionSkew, reject inherited graph immediately and fall back to fenced cold_start (0.625 accuracy, 126ms warmup).",
				"On ErrQuorumLost (correlated_cluster_outage) or coordinator loss, suspend cross-node mutations and reconstruct locally from cold_start (0.625, 155ms; 21/21 local reads preserved).",
				"When local observations diverge from inherited priors (domain_shift_prior_inversion -0.625 or overconfident_noise_amplification -0.125), discard prior and re-observe locally.",
			},
			RollbackPin:  "nectere@fe69af7b626a1b709b114c33741a41b730c8b9eb (pre-consolidation resilient baseline nectere@08404214867d7c09deb62afcd3eba54f78d2c376; cogitamus dep v1.20.2)",
			CostEnvelope: "28.0ms warm start on clean_inherited vs 120.0ms cold_start (126ms fenced skew / 155ms quorum-lost fallback).",
		},
		{
			Environment:     "pgwire-cas-storage",
			Status:          "ship_foundation",
			LeastCostChoice: "Pure-stdlib github.com/WillBeebe/pgwire at commit 573138acf15c46a2db79eab4bfab34d28eb2f77e (0 external requires, no go.sum, 11 packages passing go test -race -count=1 ./...).",
			Rationale:       "All three gen-1 blocking driver defects (rows.SetDeadline vs ctx.Err(), Close() masking *wire.PGError, and ctxGuard.end()/startup cancel leaks) are fixed in 573138a and verified across all 11 packages with -race and zero external module dependencies. Only the verifier sandbox bwrap mount omission of /usr/lib/go-1.27/src remains documented as an environment constraint.",
			SupportingReceiptIDs: []string{
				"pgwire-pkg00",
			},
			BlockingEvidenceIDs: []string{
				"trace_pgwire_gen1_driver_defects",
				"trace_pgwire_bwrap_src_mount",
			},
			ActivationConditions: []string{
				"Pin pgwire >= 573138acf15c46a2db79eab4bfab34d28eb2f77e (reject pre-fix gen-1 commits).",
				"Verify go list -m all outputs only github.com/WillBeebe/pgwire with zero go.sum dependencies.",
				"Run go test -race -count=1 ./... with toolchain GOROOT src accessible (mount /usr/lib/go-1.27/src under bwrap sandboxes).",
			},
			FailureFallbacks: []string{
				"If bwrap sandbox lacks /usr/lib/go-1.27/src mount, run host go test -race -count=1 ./... with explicit environment receipt rather than bypassing verification.",
				"If deadline expiry coincides with server *wire.PGError during Close(), preserve and propagate the typed *wire.PGError and retry idempotently.",
			},
			RollbackPin:  "pgwire@573138acf15c46a2db79eab4bfab34d28eb2f77e (report sha256:1174e2ee9b0384edd2261a2762da2190bc1905b7a569dc44caa6c5044fd2b56b)",
			CostEnvelope: "0 external dependencies; stdlib-only wire/CAS foundation.",
		},
		{
			Environment:     "live-cpu-llm-gate",
			Status:          "hold_gate",
			LeastCostChoice: "HOLD LIVE DEPLOYMENT (0 live paid calls); remain on archived-fixture / deterministic-reader pilot controls until a diverse-provider confirmation run satisfies gate-prereg-freeze-v3 (N=128, <=79,360 calls).",
			Rationale:       "Live local Qwen3 GGUF endpoints (http://127.0.0.1:8080/v1/models and http://127.0.0.1:11434/v1/models) returned reachable=false (live-blocked), reader-qwen3-primary and reader-qwen3-shadow collide on shared local-gguf FailureDomain, raw deterministic matrix21 fails worth_advancing (S=-5.12pp, R=-1.13pp), and unseen scenes g-DNLC-e05 vs best single private LC (+2.43pp, Bonf lower -0.35pp) is inconclusive. No unrun live LLM claim can be promoted.",
			SupportingReceiptIDs: []string{
				"cogitamus-pkg05-07",
				"cogitamus-pkg08-12",
			},
			BlockingEvidenceIDs: []string{
				"visual_live_probe_blocked",
				"visual_local_gguf_conflict",
				"matrix21_worth_advancing_false",
				"scenes_lc_private_inconclusive",
				"trace_visual_live_qwen3_unreachable",
			},
			ActivationConditions: []string{
				"Require live endpoint probe reachable=true across >=2 genuinely distinct provider failure domains (eliminating local-gguf common-source conflict).",
				"Execute sealed confirmation run over N=128 paired worlds under gate-prereg-freeze-v3 (e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61) within 79,360 total calls (MaxInputTokens=4096, MaxOutputTokens=1024).",
				"Pass all preregistered simultaneous Bonferroni alpha=0.01 gates (S>=3.0pp, G>=2.0pp, R>=0.0pp, HealthyDrop<=1.0pp, UnsupportedRise<=1.0pp, zero rare-failure violation) plus clear superiority over LC Private and repeated_reader.",
			},
			FailureFallbacks: []string{
				"When endpoint probe returns reachable=false, remain strictly in archived-fixture / deterministic-reader pilot mode and record live-blocked explicitly.",
				"If N=128 live confirmation fails any gate or exhibits shared-provider outage, abort live rollout, keep SplitConfirmation audit sealed, and revert to cogitamus-offline-control.",
			},
			RollbackPin:  "cogitamus@e11512aaa27992b99de5346fa2242bab8fc9dc71 (confirmation_manifest e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61)",
			CostEnvelope: "0 live USD / 0 live LLM calls currently spent; confirmation budget capped at 79,360 calls across N=128 worlds.",
		},
	}

	for i, r := range recs {
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("recommendation[%d]: %w", i, err)
		}
		for _, sid := range r.SupportingReceiptIDs {
			if _, ok := receiptSet[sid]; !ok {
				return nil, fmt.Errorf("%w: recommendation %q references missing receipt %q", ErrInvalidCatalog, r.Environment, sid)
			}
		}
		for _, bid := range r.BlockingEvidenceIDs {
			if _, ok := evidenceSet[bid]; !ok {
				return nil, fmt.Errorf("%w: recommendation %q references missing blocking evidence %q", ErrInvalidCatalog, r.Environment, bid)
			}
		}
	}

	wantEnvs := TargetEnvironments()
	gotEnvs := make([]string, len(recs))
	for i, r := range recs {
		gotEnvs[i] = r.Environment
	}
	if !slices.Equal(gotEnvs, wantEnvs) {
		return nil, fmt.Errorf("%w: environment order mismatch %v != %v", ErrInvalidCatalog, gotEnvs, wantEnvs)
	}
	return recs, nil
}
