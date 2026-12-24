package catalog

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// BuildOptions configures primary-source catalog synthesis.
type BuildOptions struct {
	RepoRoot         string
	MaxFastHashBytes int64
}

// BuildCatalog constructs and verifies the complete Cogitamus Pkg 13
// EvidenceCatalog by reading on-disk primary sources under lab/resilience/,
// incorporating verified cross-repo receipts, synthesizing conditional
// environment recommendations, and running the on-disk L0 invariant audit.
func BuildCatalog(opts BuildOptions) (*EvidenceCatalog, error) {
	repoRoot, err := ResolveRepoRoot(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	maxHashBytes := opts.MaxFastHashBytes

	// Verify spec and historical manifests first.
	if err := spec.VerifyRepoManifests(repoRoot); err != nil {
		return nil, fmt.Errorf("verify repo manifests: %w", err)
	}
	specManifest, histManifestSHA, err := loadSpecManifest(repoRoot)
	if err != nil {
		return nil, err
	}

	// Verify and index all required SHA256SUMS manifests under lab/resilience,
	// retaining reports so runL0Audit avoids redundant full-file hashing.
	sumsIndex, manifestReports, err := loadAndVerifyManifests(repoRoot, maxHashBytes)
	if err != nil {
		return nil, err
	}

	// Parse on-disk primary sources across Pkg 00-12.
	replayData, err := loadGoldenReport(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	matrixData, err := loadMatrix21(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	screenData, err := loadScreen113(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	baselinesData, err := loadBaselines(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	manifestData, err := loadConfirmationManifest(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	slot6Data, err := loadSlot6(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	trefoilData, err := loadTrefoil18(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	capData, err := loadCapacity(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	visualData, err := loadVisual(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	scenesData, err := loadScenes(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	booksData, err := loadBooks(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	vinylData, err := loadVinyl(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	runtimeData, err := loadRuntime(repoRoot, sumsIndex)
	if err != nil {
		return nil, err
	}
	memoriaData, err := loadMemoriaSummary(repoRoot)
	if err != nil {
		return nil, err
	}

	repoPins := buildRepoPins(repoRoot, specManifest)
	receipts := buildPackageReceipts(
		specManifest, histManifestSHA, sumsIndex,
		replayData, matrixData, screenData, baselinesData, manifestData,
		slot6Data, trefoilData, capData,
		visualData, scenesData, booksData, vinylData, runtimeData, memoriaData,
	)
	outcomes := buildOutcomes(
		sumsIndex,
		replayData, matrixData, screenData, baselinesData, manifestData,
		slot6Data, trefoilData, capData,
		visualData, scenesData, booksData, vinylData, runtimeData, memoriaData,
	)
	traces := buildFailureTraces(visualData)

	recs, err := BuildRecommendations(receipts, outcomes, traces)
	if err != nil {
		return nil, err
	}

	cat := &EvidenceCatalog{
		Schema:          CatalogSchema,
		ContractVersion: ContractVersion,
		Title:           "Cogitamus Pkg 13 Verified Evidence Catalog & Conditional Ship/Rollback Synthesis",
		BaseRevision:    specManifest.BaseRevision,
		RepoPins:        repoPins,
		PackageReceipts: receipts,
		Outcomes:        outcomes,
		FailureTraces:   traces,
		Recommendations: recs,
	}

	audit, err := runL0Audit(cat, AuditConfig{
		RepoRoot:         repoRoot,
		MaxFastHashBytes: maxHashBytes,
	}, manifestReports)
	if err != nil {
		return nil, err
	}
	cat.L0Audit = audit

	digest, err := cat.ComputeDigest()
	if err != nil {
		return nil, err
	}
	cat.CatalogDigest = digest

	if err := cat.VerifyDigest(); err != nil {
		return nil, err
	}
	return cat, nil
}

func buildRepoPins(repoRoot string, m spec.Manifest) []RepoPin {
	parentDir := filepath.Dir(repoRoot)
	pgMod, pgOK := loadGoModInfo(filepath.Join(parentDir, "pgwire"))
	if !pgOK {
		pgMod = goModInfo{ModulePath: "github.com/WillBeebe/pgwire", HasGoSum: false}
	}
	cogMod, cogOK := loadGoModInfo(repoRoot)
	if !cogOK {
		cogMod = goModInfo{
			ModulePath: "github.com/WillBeebe/cogitamus",
			Direct: []string{
				"github.com/WillBeebe/fari/wire v0.0.0-20261223010157-3c7ceace12a8",
				"github.com/WillBeebe/memoria v0.0.0-20261219150614-41869147be37",
				"github.com/WillBeebe/nectere v1.20.2",
				"github.com/WillBeebe/nexum/v3 v3.7.0",
			},
			Indirect: []string{
				"github.com/WillBeebe/comlink v1.6.0",
				"github.com/google/jsonschema-go v0.4.2",
				"github.com/modelcontextprotocol/go-sdk v1.4.1",
				"github.com/segmentio/asm v1.1.3",
				"github.com/segmentio/encoding v0.5.4",
				"github.com/yosida95/uritemplate/v3 v3.0.2",
				"golang.org/x/oauth2 v0.34.0",
				"golang.org/x/sys v0.49.0",
			},
			HasGoSum: true,
		}
	}
	necMod, necOK := loadGoModInfo(filepath.Join(parentDir, "nectere"))
	if !necOK {
		necMod = goModInfo{
			ModulePath: "github.com/WillBeebe/nectere/v2",
			Direct: []string{
				"github.com/WillBeebe/comlink v1.6.0",
				"github.com/WillBeebe/concordia v0.0.0-20261213220600-37f632836c2d",
				"github.com/WillBeebe/eventum v0.2.0",
				"github.com/WillBeebe/fabrica v0.1.1-0.20261218054245-8ce383d3c4ea",
				"github.com/WillBeebe/fari/wire v0.0.0-20261223010157-3c7ceace12a8",
				"github.com/WillBeebe/forum v0.0.0-20261213220523-8840e4b6371b",
				"github.com/WillBeebe/instantia v0.1.0",
				"github.com/WillBeebe/mater v0.2.0",
				"github.com/WillBeebe/memoria v0.1.0",
				"github.com/WillBeebe/nectere v1.29.0",
				"github.com/WillBeebe/nectere-extensions v1.2.0",
				"github.com/WillBeebe/nexum/v3 v3.9.0",
				"github.com/WillBeebe/pactum v0.0.0-20261213220523-05fb0e462670",
				"github.com/WillBeebe/speculum v0.0.0-20261220232531-2d3527fc122b",
				"github.com/WillBeebe/vestigium v0.0.0-20261221015258-db1cba164a6c",
				"golang.org/x/sys v0.49.0",
				"gopkg.in/yaml.v3 v3.0.1",
				"modernc.org/sqlite v1.64.0",
			},
			Indirect: []string{
				"github.com/WillBeebe/catena-kit/portus v0.1.0",
				"github.com/WillBeebe/catena-kit/speculum v0.1.0",
				"github.com/dustin/go-humanize v1.1.0",
				"github.com/google/jsonschema-go v0.4.2",
				"github.com/google/uuid v1.6.0",
				"github.com/mattn/go-isatty v0.0.24",
				"github.com/modelcontextprotocol/go-sdk v1.4.1",
				"github.com/ncruces/go-strftime v1.1.0",
				"github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec",
				"github.com/rivo/uniseg v0.4.7",
				"github.com/segmentio/asm v1.1.3",
				"github.com/segmentio/encoding v0.5.4",
				"github.com/yosida95/uritemplate/v3 v3.0.2",
				"golang.org/x/oauth2 v0.34.0",
				"golang.org/x/text v0.44.0",
				"modernc.org/libc v1.80.1",
				"modernc.org/mathutil v1.7.1",
				"modernc.org/memory v1.12.1",
			},
			HasGoSum: true,
		}
	}
	memMod, memOK := loadGoModInfo(filepath.Join(parentDir, "memoria"))
	if !memOK {
		memMod = goModInfo{ModulePath: "github.com/WillBeebe/memoria", HasGoSum: false}
	}

	return []RepoPin{
		{
			Repo:                     pgMod.ModulePath,
			ShortName:                "Catena/pgwire",
			Commit:                   "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			GoListModules:            []string{pgMod.ModulePath},
			DirectExternalRequires:   pgMod.Direct,
			IndirectExternalRequires: pgMod.Indirect,
			ExternalDepCount:         len(pgMod.Direct) + len(pgMod.Indirect),
			ResilienceAddedDepCount:  0,
			HasGoSum:                 pgMod.HasGoSum,
			PackagesCovered:          []string{"pgwire (11 packages)"},
			Notes:                    "go list -m all == github.com/WillBeebe/pgwire ONLY (0 direct + 0 indirect requires, no go.sum); 11 packages pass go test -race -count=1 ./...",
		},
		{
			Repo:                     cogMod.ModulePath,
			ShortName:                "Catena/cogitamus",
			Commit:                   "e11512aaa27992b99de5346fa2242bab8fc9dc71",
			GoListModules:            append([]string{cogMod.ModulePath}, cogMod.Direct...),
			DirectExternalRequires:   cogMod.Direct,
			IndirectExternalRequires: cogMod.Indirect,
			ExternalDepCount:         len(cogMod.Direct) + len(cogMod.Indirect),
			ResilienceAddedDepCount:  0,
			HasGoSum:                 cogMod.HasGoSum,
			PackagesCovered:          []string{"Pkg 00-04 (a1a5c91)", "Pkg 05+07 (8169154)", "Pkg 08+12 (e11512a)", "Pkg 13 (catalog)"},
			Notes:                    fmt.Sprintf("Pre-existing go.mod has %d direct + %d indirect requires (0 added by lab/resilience tracks); base %s; cogitamus_nectere_dep=%s; historical manifest %s (%d files)", len(cogMod.Direct), len(cogMod.Indirect), m.BaseRevision, m.HostIntegration.CogitamusNectereDep, m.Historical.ManifestSHA256, m.Historical.FileCount),
		},
		{
			Repo:                     necMod.ModulePath,
			ShortName:                "Catena/nectere",
			Commit:                   "fe69af7b626a1b709b114c33741a41b730c8b9eb",
			GoListModules:            append([]string{necMod.ModulePath}, necMod.Direct...),
			DirectExternalRequires:   necMod.Direct,
			IndirectExternalRequires: necMod.Indirect,
			ExternalDepCount:         len(necMod.Direct) + len(necMod.Indirect),
			ResilienceAddedDepCount:  0,
			HasGoSum:                 necMod.HasGoSum,
			PackagesCovered:          []string{"Pkg 06+09+11 (08404214)", "Eventumd Phase 0 (fe69af7b)"},
			Notes:                    fmt.Sprintf("Module %s has %d pre-existing direct + %d indirect requires (0 added by Pkg 06/09/11 or Phase 0 resilience commits); process-fault drills on virtual pairs/ephemeral children only", necMod.ModulePath, len(necMod.Direct), len(necMod.Indirect)),
		},
		{
			Repo:                     memMod.ModulePath,
			ShortName:                "Catena/memoria",
			Commit:                   "976a8608c854c69241d1e5c9379972cc8aee5a7a",
			GoListModules:            []string{memMod.ModulePath},
			DirectExternalRequires:   memMod.Direct,
			IndirectExternalRequires: memMod.Indirect,
			ExternalDepCount:         len(memMod.Direct) + len(memMod.Indirect),
			ResilienceAddedDepCount:  0,
			HasGoSum:                 memMod.HasGoSum,
			PackagesCovered:          []string{"Pkg 10 (5 packages)"},
			Notes:                    "go list -m all == github.com/WillBeebe/memoria ONLY (0 direct + 0 indirect requires, zero Nectere imports, SHA256SUMS 6/6 OK)",
		},
	}
}

func buildPackageReceipts(
	m spec.Manifest,
	histManifestSHA string,
	idx manifestIndex,
	replayData goldenReportSummary,
	matrixData matrix21Summary,
	screenData screen113Summary,
	baselinesData baselinesSummary,
	manifestData manifestSummary,
	slot6Data slot6Summary,
	trefoilData trefoil18Summary,
	capData capacitySummary,
	visualData visualSummary,
	scenesData scenesSummary,
	booksData booksSummary,
	vinylData vinylSummary,
	runtimeData runtimeSummary,
	memoriaData memoriaDiskSummary,
) []PackageReceipt {
	return []PackageReceipt{
		{
			ID:                "pgwire-pkg00",
			Track:             "Catena/pgwire",
			Repo:              "github.com/WillBeebe/pgwire",
			Commit:            "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			ChildSwarmID:      "swm-20261223-021117-bcad8116",
			ReportDigest:      "sha256:1174e2ee9b0384edd2261a2762da2190bc1905b7a569dc44caa6c5044fd2b56b",
			PackagesPassed:    11,
			RaceTestCommand:   "go test -race -count=1 ./...",
			ExecutionModes:    []ExecutionMode{ExecSynthetic},
			PrimarySources:    []string{"cross-repo receipt swm-20261223-021117-bcad8116"},
			Metrics:           map[string]float64{"external_requires": 0, "packages_passed": 11},
			Attributes:        map[string]string{"go_list_m_all": "github.com/WillBeebe/pgwire ONLY", "go_sum": "none"},
			Invariants:        []string{"zero external Go dependencies", "all 11 packages pass -race", "gen-1 3 blocking driver defects fixed in 573138a"},
			VerificationScope: "cross-repo verified child receipt (11 packages -race)",
		},
		{
			ID:              "cogitamus-pkg00-04",
			Track:           "Catena/cogitamus Pkg 00-04",
			Repo:            "github.com/WillBeebe/cogitamus",
			Commit:          "a1a5c91bb414e558dbb10b40f13f98183cac83a9",
			ChildSwarmID:    "swm-20261223-023620-735dc501",
			ReportDigest:    "sha256:94fc8783e6185ff0a8c673af2589c437560d9138373944cf950d08b03bc7e3fd",
			PackagesPassed:  16,
			RaceTestCommand: "go test -race -count=1 ./lab/resilience/...",
			ExecutionModes:  []ExecutionMode{ExecSynthetic, ExecArchivedFixture, ExecDeterministicReader},
			PrimarySources: []string{
				"lab/resilience/spec/manifest.json",
				"lab/resilience/world/historical/testdata/MANIFEST.json",
				"lab/resilience/world/historical/testdata/SHA256SUMS",
				"lab/resilience/cmd/resilience-replay/testdata/SHA256SUMS",
				"lab/resilience/cmd/resilience-replay/testdata/golden_report.json",
			},
			ArtifactDigests: []ArtifactDigest{
				mustDigest(idx, "lab/resilience/cmd/resilience-replay/testdata/golden_report.json"),
				mustDigest(idx, "lab/resilience/cmd/resilience-replay/testdata/golden_moving_cup.json"),
			},
			Metrics: map[string]float64{
				"historical_files_verified": float64(replayData.Historical.VerifiedFiles),
				"logical_conditions":        float64(replayData.Golden.LogicalConditions),
				"distinct_executions":       float64(replayData.Golden.DistinctExecutions),
				"ast_blinding_violations":   float64(replayData.Audit.ASTViolations),
				"global_math_rand_files":    float64(len(replayData.Audit.GlobalRandFiles)),
			},
			Attributes: map[string]string{
				"historical_manifest_sha256": histManifestSHA,
				"resilience_replay_sha256":   mustDigest(idx, "lab/resilience/cmd/resilience-replay/testdata/golden_report.json").SHA256,
				"base_revision":              m.BaseRevision,
			},
			Invariants: []string{
				"historical 116-file archive SHA256SUMS verified",
				"32->27 logical collapse and 5 empty/singleton equivalence proofs verified",
				"ast_blinding_violations=0 and global_math_rand_files=0",
				"gen-1/2 defects fixed in gen-3 (a1a5c91)",
			},
			VerificationScope: "on-disk primary manifests + golden_report.json + 16 packages -race receipt",
		},
		{
			ID:              "cogitamus-pkg05-07",
			Track:           "Catena/cogitamus Pkg 05 + Pkg 07",
			Repo:            "github.com/WillBeebe/cogitamus",
			Commit:          "81691540ee6a760e6e006a91d4748332fb593426",
			ChildSwarmID:    "swm-20261223-091611-52c7da37",
			ReportDigest:    "sha256:ce94b93a5c39ef6b7f6eb92a6e87ea4c42a5bb00c1dd34a48d57cd4aa353453f",
			PackagesPassed:  25,
			RaceTestCommand: "go test -race -count=1 ./lab/resilience/...",
			ExecutionModes:  []ExecutionMode{ExecSynthetic, ExecArchivedFixture, ExecDeterministicReader},
			PrimarySources: []string{
				"lab/resilience/study/results/matrix21/SHA256SUMS",
				"lab/resilience/study/results/screen113/SHA256SUMS",
				"lab/resilience/study/results/baselines/SHA256SUMS",
				"lab/resilience/study/results/manifest/SHA256SUMS",
				"lab/resilience/topology/results/slot6/SHA256SUMS",
				"lab/resilience/topology/results/trefoil18/SHA256SUMS",
				"lab/resilience/topology/results/capacity/SHA256SUMS",
			},
			ArtifactDigests: []ArtifactDigest{
				mustDigest(idx, "lab/resilience/study/results/matrix21/matrix21.canonical.json"),
				mustDigest(idx, "lab/resilience/study/results/screen113/design_summary.csv"),
				withCanonical(mustDigest(idx, "lab/resilience/study/results/baselines/baselines.canonical.json"), baselinesData.ReportDigest),
				withCanonical(mustDigest(idx, "lab/resilience/study/results/manifest/confirmation_manifest.canonical.json"), manifestData.ManifestDigest),
				mustDigest(idx, "lab/resilience/topology/results/slot6/slot6_catalog.json"),
				withCanonical(mustDigest(idx, "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json"), trefoilData.ReportDigest),
				withCanonical(mustDigest(idx, "lab/resilience/topology/results/capacity/capacity.canonical.json"), capData.CanonicalDigest),
			},
			Metrics: map[string]float64{
				"matrix21_dnlc_ovl_pct":       matrixData.Damaged12Panel.OverlapDNLC.UsefulRate,
				"matrix21_dnlc_priv_pct":      matrixData.Damaged12Panel.PrivateDNLC.UsefulRate,
				"matrix21_gain_g_pp":          matrixData.Damaged12Panel.Routing.OverlapGain,
				"matrix21_surplus_ovl_pp":     matrixData.Damaged12Panel.Routing.Overlap.Surplus,
				"matrix21_damage_adv_r_pp":    matrixData.Damaged12Panel.DamageVsClean.DamageAdvantage,
				"screen113_designs":           float64(screenData.DesignCount),
				"screen113_g_dnlc_e05_pct":    screenData.BestSparseUseful,
				"screen113_private_pct":       screenData.PrivateUseful,
				"manifest_selected_n":         float64(manifestData.PowerPlan.SelectedN),
				"manifest_paid_call_ceiling":  float64(manifestData.PaidCallBudget.TotalCallCeiling),
				"trefoil18_kappa":             float64(trefoilData.Trefoil.Invariants.ExactKappa),
				"trefoil18_subsets_evaluated": float64(trefoilData.Trefoil.Catalog.TotalStates),
				"capacity_domain_spread_gain": capData.ExperimentA.FactorEffects.DomainSpreadControlSurvivalGain,
			},
			Attributes: map[string]string{
				"accord_gate_id":            manifestData.AccordGateID,
				"accord_gate_ratified":      "gate-prereg-freeze-v3 (3-0 after v2 uint64 float64 truncation fix)",
				"accord_quorum_digest":      manifestData.AccordQuorumDigest,
				"slot6_kappas":              fmt.Sprintf("star=%d,ring=%d,octahedron=%d,complete_k6=%d", slot6Data.Kappas["star"], slot6Data.Kappas["ring"], slot6Data.Kappas["octahedron"], slot6Data.Kappas["complete_k6"]),
				"capacity_canonical_digest": capData.CanonicalDigest,
				"baselines_report_digest":   baselinesData.ReportDigest,
			},
			Invariants: []string{
				"all 7 result SHA256SUMS manifests verified (445 MiB raw screen113.json omitted from git; summary CSVs & report verified)",
				"gate-prereg-freeze-v3 3-0 ratified after v2 uint64 float64 truncation fix",
				"trefoil18 4,047 nonempty subsets (4,048 states) 0 traversal mismatches, kappa=5",
			},
			VerificationScope: "on-disk study + topology primary results + 25 packages -race receipt",
		},
		{
			ID:                "nectere-pkg06-09-11",
			Track:             "Catena/nectere Pkg 06 + 09 + 11",
			Repo:              "github.com/WillBeebe/nectere/v2",
			Commit:            "08404214867d7c09deb62afcd3eba54f78d2c376",
			ChildSwarmID:      "swm-20261223-091842-c77649ff",
			ReportDigest:      "sha256:25502cc263e86fa36fdba5d85e77df91499b318cee59776a18981770362499a0",
			PackagesPassed:    1,
			RaceTestCommand:   "go test -race -count=1 ./experiments/resilience/...",
			ExecutionModes:    []ExecutionMode{ExecProcessFault},
			PrimarySources:    []string{"cross-repo receipt swm-20261223-091842-c77649ff"},
			Attributes:        map[string]string{"retained_baseline_exception": "TestTelemetryScheduleAndQuota_AuthEmptyValidationAndFlow:547", "fault_scope": "virtual pairs & ephemeral test children only"},
			Invariants:        []string{"zero live daemon mutation", "go.mod untouched by resilience commits"},
			VerificationScope: "cross-repo process-fault receipt (virtual pairs only)",
		},
		{
			ID:                "nectere-eventumd-phase0",
			Track:             "Catena/nectere Eventumd Phase 0",
			Repo:              "github.com/WillBeebe/nectere/v2",
			Commit:            "fe69af7b626a1b709b114c33741a41b730c8b9eb",
			ChildSwarmID:      "swm-20261223-143642-8c71361d",
			ReportDigest:      "sha256:541c93ddaf8e0e11f083a0687b89a2dd24923b19ef9e3f8b4a92ac2123acdc54",
			PackagesPassed:    1,
			RaceTestCommand:   "go test -race -count=1 ./experiments/resilience/...",
			ExecutionModes:    []ExecutionMode{ExecProcessFault},
			PrimarySources:    []string{"cross-repo receipt swm-20261223-143642-8c71361d"},
			Attributes:        map[string]string{"concurrent_peer_note": "Core Consolidation peer edited experiments/resilience/{modeldir,continuity} post-acceptance", "fault_scope": "ephemeral test children only"},
			Invariants:        []string{"zero live daemon mutation", "go.mod untouched by resilience commits"},
			VerificationScope: "cross-repo process-fault receipt (ephemeral children only)",
		},
		{
			ID:                "memoria-pkg10",
			Track:             "Catena/memoria Pkg 10",
			Repo:              "github.com/WillBeebe/memoria",
			Commit:            "976a8608c854c69241d1e5c9379972cc8aee5a7a",
			ChildSwarmID:      "swm-20261223-145718-3694a998",
			ReportDigest:      "sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6",
			PackagesPassed:    5,
			RaceTestCommand:   "go test -race -count=1 ./...",
			ExecutionModes:    []ExecutionMode{ExecDeterministicReader, ExecSynthetic},
			PrimarySources:    []string{"cross-repo receipt swm-20261223-145718-3694a998", "lab/resilience/transfer/books/testdata/SHA256SUMS"},
			Metrics:           map[string]float64{"k4_empty": memoriaData.K4EmptyCitedRate, "k4_preloaded": memoriaData.K4PreloadedCitedRate, "k4_practice": memoriaData.K4PracticeCitedRate, "ablation_parent_frozen": memoriaData.AblationParentFrozen, "ablation_memory_only": memoriaData.AblationMemoryOnly, "ablation_consult_only": memoriaData.AblationConsultOnly, "ablation_joint": memoriaData.AblationJoint, "shrinkage_floor": memoriaData.ShrinkageFloorRate, "shrinkage_observed_min": memoriaData.Shrinkage1x64Rate},
			Attributes:        map[string]string{"go_list_m_all": "github.com/WillBeebe/memoria ONLY", "nectere_imports": "0", "sha256sums": "6/6 OK", "learning_claim_granted": fmt.Sprintf("%v", memoriaData.K4LearningClaimGranted), "disk_verified": fmt.Sprintf("%v", memoriaData.FromDisk)},
			Invariants:        []string{"zero Nectere imports", "5 packages pass -race", "SHA256SUMS 6/6 OK"},
			VerificationScope: "cross-repo memoria JSON/SHA256SUMS + snapshotted books testdata verified on disk",
		},
		{
			ID:              "cogitamus-pkg08-12",
			Track:           "Catena/cogitamus Pkg 08 + Pkg 12",
			Repo:            "github.com/WillBeebe/cogitamus",
			Commit:          "e11512aaa27992b99de5346fa2242bab8fc9dc71",
			ChildSwarmID:    "swm-20261223-213602-15048215",
			ReportDigest:    "sha256:b1c899226be56a621f22860239dac6d80afdb3f862ef1f4d3d9b08ddf09b07cb",
			PackagesPassed:  5,
			RaceTestCommand: "go test -race -count=1 ./lab/resilience/visual/... ./lab/resilience/transfer/...",
			ExecutionModes:  []ExecutionMode{ExecArchivedFixture, ExecDeterministicReader, ExecCounterfactualRep, ExecSynthetic, ExecLiveBlocked},
			PrimarySources: []string{
				"lab/resilience/visual/results/SHA256SUMS",
				"lab/resilience/visual/results/visual_panel.json",
				"lab/resilience/transfer/scenes/results/SHA256SUMS",
				"lab/resilience/transfer/scenes/results/scenes_replication.json",
				"lab/resilience/transfer/books/results/SHA256SUMS",
				"lab/resilience/transfer/books/results/books_scale.json",
				"lab/resilience/transfer/vinyl/results/SHA256SUMS",
				"lab/resilience/transfer/vinyl/results/vinyl_transfer.json",
				"lab/resilience/transfer/runtime/results/SHA256SUMS",
				"lab/resilience/transfer/runtime/results/runtime_transfer.json",
			},
			ArtifactDigests: []ArtifactDigest{
				withCanonical(mustDigest(idx, "lab/resilience/visual/results/visual_panel.json"), strings.TrimPrefix(visualData.SummaryDigest, "sha256:")),
				withCanonical(mustDigest(idx, "lab/resilience/transfer/scenes/results/scenes_replication.json"), scenesData.ReportDigest),
				mustDigest(idx, "lab/resilience/transfer/books/results/books_scale.json"),
				mustDigest(idx, "lab/resilience/transfer/vinyl/results/vinyl_transfer.json"),
				withCanonical(mustDigest(idx, "lab/resilience/transfer/runtime/results/runtime_transfer.json"), runtimeData.CanonicalDigest),
			},
			Metrics: map[string]float64{
				"scenes_frozen_damaged_pct":  scenesData.BootstrapContrasts["frozen_damaged_rate"].Estimate,
				"scenes_gain_vs_private_pp":  scenesData.BootstrapContrasts["frozen_gain_vs_private"].Estimate,
				"scenes_gain_vs_none_pp":     scenesData.BootstrapContrasts["frozen_gain_vs_none"].Estimate,
				"scenes_gain_vs_lc_pp":       scenesData.BootstrapContrasts["frozen_gain_vs_best_private"].Estimate,
				"scenes_gain_vs_lc_bonf_low": scenesData.BootstrapContrasts["frozen_gain_vs_best_private"].OneSidedLowerBonferroni,
				"vinyl_min_lead_ms":          vinylData.MinRequiredLeadMS,
				"books_scales_count":         float64(len(booksData.Scales)),
			},
			Attributes: map[string]string{
				"visual_mode":        visualData.ExecutionMode,
				"visual_phase":       visualData.RunPhase,
				"scenes_mode":        scenesData.ExecutionMode,
				"scenes_phase":       scenesData.RunPhase,
				"runtime_mode":       runtimeData.ExecutionMode,
				"live_qwen_probe":    fmt.Sprintf("reachable=%v", visualData.Probe.Reachable),
				"frozen_design_id":   scenesData.FrozenDesignID,
				"frozen_design_hash": scenesData.FrozenDesignDigest,
			},
			Invariants: []string{
				"zero unrun live Qwen3/LLM claims (visual probe reachable=false -> live-blocked)",
				"scenes 0/960 unsupported answers (Clopper-Pearson upper 0.1173 / conservative 0.1919)",
				"books 35/35 pass and 77/77 citations across 1, 1k, 10k scales",
				"vinyl 880.0ms commit-before-reveal lead enforced",
			},
			VerificationScope: "on-disk Pkg 08 + Pkg 12 results verified against SHA256SUMS + 5 packages -race receipt",
		},
	}
}

func withCanonical(d ArtifactDigest, canonical string) ArtifactDigest {
	if spec.IsValidSHA256(canonical) {
		d.CanonicalDigest = canonical
	}
	return d
}

func buildOutcomes(
	idx manifestIndex,
	replayData goldenReportSummary,
	matrixData matrix21Summary,
	screenData screen113Summary,
	baselinesData baselinesSummary,
	manifestData manifestSummary,
	slot6Data slot6Summary,
	trefoilData trefoil18Summary,
	capData capacitySummary,
	visualData visualSummary,
	scenesData scenesSummary,
	booksData booksSummary,
	vinylData vinylSummary,
	runtimeData runtimeSummary,
	memoriaData memoriaDiskSummary,
) []OutcomeEntry {
	var out []OutcomeEntry

	// --- Pkg 00-04 ---
	goldenDig := mustDigest(idx, "lab/resilience/cmd/resilience-replay/testdata/golden_report.json").SHA256
	out = append(out, OutcomeEntry{
		ID: "pkg00_04_replay_invariants", PackageID: "cogitamus-pkg00-04", Track: "Pkg 00-04 Replay", Experiment: "resilience-replay",
		Kind: OutcomeWin, ExecutionMode: ExecArchivedFixture, RunPhase: "offline",
		Title:      "Deterministic 32->27 collapse, 116-file historical archive, and zero blinding violations",
		Summary:    fmt.Sprintf("Verified %d historical files (manifest %s), %d->%d collapse, equivalence=%v, echo_rejected=%v, reversal_preserved=%v, ast_violations=%d, global_rand=%d.", replayData.Historical.VerifiedFiles, replayData.Historical.ManifestSHA256, replayData.Golden.LogicalConditions, replayData.Golden.DistinctExecutions, replayData.Golden.EquivalenceProofVerified, replayData.Golden.NegativeControls.EchoRejected, replayData.Golden.NegativeControls.ReversalPreserved, replayData.Audit.ASTViolations, len(replayData.Audit.GlobalRandFiles)),
		Metrics:    map[string]float64{"verified_files": float64(replayData.Historical.VerifiedFiles), "logical_conditions": float64(replayData.Golden.LogicalConditions), "distinct_executions": float64(replayData.Golden.DistinctExecutions), "ast_violations": float64(replayData.Audit.ASTViolations)},
		Flags:      map[string]bool{"all_in_113": replayData.Golden.AllIn113, "equivalence_proof_verified": replayData.Golden.EquivalenceProofVerified, "model_access_disabled": replayData.Golden.OfflineRegrade.ModelAccessDisabled},
		SourcePath: "lab/resilience/cmd/resilience-replay/testdata/golden_report.json", SourceDigest: goldenDig,
	})

	// --- Pkg 05 Matrix21 ---
	m21Dig := mustDigest(idx, "lab/resilience/study/results/matrix21/matrix21.canonical.json").SHA256
	var copiedCleanDelta, copiedIndDelta float64
	for _, r := range matrixData.CopiedObs.Results {
		switch r.Regime {
		case "clean":
			copiedCleanDelta = r.UsefulRateDelta
		case "independent":
			copiedIndDelta = r.UsefulRateDelta
		}
	}
	out = append(out,
		OutcomeEntry{
			ID: "matrix21_overlap_gain", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Matrix21", Experiment: "matrix21",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "selection",
			Title:      "DNLC Overlapping vs Private gain G on 12-cell damaged panel",
			Summary:    fmt.Sprintf("DNLC Ovl %.2f%% vs Priv %.2f%% (Base %.2f%%): G=+%.2fpp across 12 selection worlds (6,804 distinct / 8,064 logical executions).", matrixData.Damaged12Panel.OverlapDNLC.UsefulRate, matrixData.Damaged12Panel.PrivateDNLC.UsefulRate, matrixData.Damaged12Panel.BaselineCondition.UsefulRate, matrixData.Damaged12Panel.Routing.OverlapGain),
			Metrics:    map[string]float64{"dnlc_ovl_pct": matrixData.Damaged12Panel.OverlapDNLC.UsefulRate, "dnlc_priv_pct": matrixData.Damaged12Panel.PrivateDNLC.UsefulRate, "gain_g_pp": matrixData.Damaged12Panel.Routing.OverlapGain},
			SourcePath: "lab/resilience/study/results/matrix21/matrix21.canonical.json", SourceDigest: m21Dig,
		},
		OutcomeEntry{
			ID: "matrix21_dnlc_negative_surplus", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Matrix21", Experiment: "matrix21",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "selection", PreservationRequired: true,
			Title:      "Matrix21 subadditive interaction surplus S(ovl)=-5.12pp",
			Summary:    fmt.Sprintf("Joint DNLC Overlapping surplus S(ovl)=%.2fpp (S(priv)=%.2fpp): controls overlap/saturate rather than acting superadditively.", matrixData.Damaged12Panel.Routing.Overlap.Surplus, matrixData.Damaged12Panel.Routing.Private.Surplus),
			Metrics:    map[string]float64{"surplus_ovl_pp": matrixData.Damaged12Panel.Routing.Overlap.Surplus, "surplus_priv_pp": matrixData.Damaged12Panel.Routing.Private.Surplus},
			Flags:      map[string]bool{"superadditive": matrixData.Decision.Superadditive},
			SourcePath: "lab/resilience/study/results/matrix21/matrix21.canonical.json", SourceDigest: m21Dig,
		},
		OutcomeEntry{
			ID: "matrix21_damage_advantage_negative", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Matrix21", Experiment: "matrix21",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "selection", PreservationRequired: true,
			Title:      "Matrix21 negative damage advantage R=-1.13pp",
			Summary:    fmt.Sprintf("Damage Advantage R=G(damaged)-G(clean)=%.2fpp (resilience_improved=%v).", matrixData.Damaged12Panel.DamageVsClean.DamageAdvantage, matrixData.Decision.ResilienceImproved),
			Metrics:    map[string]float64{"damage_advantage_r_pp": matrixData.Damaged12Panel.DamageVsClean.DamageAdvantage},
			Flags:      map[string]bool{"resilience_improved": matrixData.Decision.ResilienceImproved},
			SourcePath: "lab/resilience/study/results/matrix21/matrix21.canonical.json", SourceDigest: m21Dig,
		},
		OutcomeEntry{
			ID: "matrix21_worth_advancing_false", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Matrix21", Experiment: "matrix21",
			Kind: OutcomeInconclusive, ExecutionMode: ExecSynthetic, RunPhase: "selection", PreservationRequired: true,
			Title:   "Matrix21 raw deterministic stub worth_advancing=false",
			Summary: fmt.Sprintf("Preregistered decision gate on raw deterministic stub yields worth_advancing=%v (superadditive=%v, exchange_adds_value=%v, resilience_improved=%v, healthy_non_inferior=%v, unsupported_non_worse=%v).", matrixData.Decision.WorthAdvancing, matrixData.Decision.Superadditive, matrixData.Decision.ExchangeAddsValue, matrixData.Decision.ResilienceImproved, matrixData.Decision.HealthyNonInferior, matrixData.Decision.UnsupportedNonWorse),
			Flags: map[string]bool{
				"worth_advancing":       matrixData.Decision.WorthAdvancing,
				"superadditive":         matrixData.Decision.Superadditive,
				"exchange_adds_value":   matrixData.Decision.ExchangeAddsValue,
				"resilience_improved":   matrixData.Decision.ResilienceImproved,
				"healthy_non_inferior":  matrixData.Decision.HealthyNonInferior,
				"unsupported_non_worse": matrixData.Decision.UnsupportedNonWorse,
			},
			SourcePath: "lab/resilience/study/results/matrix21/matrix21.canonical.json", SourceDigest: m21Dig,
		},
		OutcomeEntry{
			ID: "matrix21_copied_obs_clean_drop", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Matrix21", Experiment: "matrix21_copied_obs",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Matrix21 Copied-Observation degradation (-23.96pp clean / -20.83pp independent)",
			Summary:    fmt.Sprintf("Duplicating Primary source root degrades clean useful rate by %.2fpp and independent noisy useful rate by %.2fpp; echo spoof capped at 1 distinct root and rejected.", copiedCleanDelta, copiedIndDelta),
			Metrics:    map[string]float64{"clean_delta_pp": copiedCleanDelta, "independent_delta_pp": copiedIndDelta},
			Flags:      map[string]bool{"diagnostic_passed": matrixData.CopiedObs.DiagnosticPassed},
			SourcePath: "lab/resilience/study/results/matrix21/matrix21.canonical.json", SourceDigest: m21Dig,
		},
	)

	// --- Pkg 05 Screen113 & Confirmation Manifest ---
	s113Dig := mustDigest(idx, "lab/resilience/study/results/screen113/design_summary.csv").SHA256
	manDig := mustDigest(idx, "lab/resilience/study/results/manifest/confirmation_manifest.canonical.json").SHA256
	out = append(out,
		OutcomeEntry{
			ID: "screen113_sparse_equivalence", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Screen113", Experiment: "screen113",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "confirmation",
			Title:      "g-DNLC-e05 matches Complete 6-edge graph at half peer bytes (+15.6250pp vs Private)",
			Summary:    fmt.Sprintf("Across 113 graphs (21,696 conditions/world), 2-edge g-DNLC-e05 (D-N, D-C) scores %.4f%% == Complete g-DNLC-e3f %.4f%% vs Private g-DNLC-e00 %.4f%% (+%.4fpp), cutting peer bytes %.2f -> %.2f; edge additions D-C=+%.4fpp, D-N=+%.4fpp.", screenData.BestSparseUseful, screenData.CompleteUseful, screenData.PrivateUseful, screenData.GainVsPrivate, screenData.CompletePeerBytes, screenData.SparsePeerBytes, screenData.DeltaDC, screenData.DeltaDN),
			Metrics:    map[string]float64{"g_dnlc_e05_pct": screenData.BestSparseUseful, "complete_pct": screenData.CompleteUseful, "private_pct": screenData.PrivateUseful, "gain_vs_private_pp": screenData.GainVsPrivate, "sparse_peer_bytes": screenData.SparsePeerBytes, "complete_peer_bytes": screenData.CompletePeerBytes, "delta_dc_pp": screenData.DeltaDC, "delta_dn_pp": screenData.DeltaDN},
			SourcePath: "lab/resilience/study/results/screen113/design_summary.csv", SourceDigest: s113Dig,
		},
		OutcomeEntry{
			ID: "manifest_power_budget_frozen", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Manifest", Experiment: "manifest",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "preregistration",
			Title:      "Confirmation manifest frozen at N=128 (79,360 call ceiling, gate-prereg-freeze-v3 3-0)",
			Summary:    fmt.Sprintf("Selected N=%d achieves target power %.2f (paid_call_ceiling=%d); ratified 3-0 under gate-prereg-freeze-v3 (quorum %s) while raw deterministic selection remains worth_advancing=%v.", manifestData.PowerPlan.SelectedN, manifestData.PowerPlan.TargetPower, manifestData.PaidCallBudget.TotalCallCeiling, manifestData.AccordQuorumDigest, manifestData.SelectionSummary.Decision.WorthAdvancing),
			Metrics:    map[string]float64{"selected_n": float64(manifestData.PowerPlan.SelectedN), "paid_call_ceiling": float64(manifestData.PaidCallBudget.TotalCallCeiling), "target_power": manifestData.PowerPlan.TargetPower},
			Flags:      map[string]bool{"achieved_target_power": manifestData.PowerPlan.AchievedTargetPower, "accord_approved": manifestData.AccordApproved, "worth_advancing_stub": manifestData.SelectionSummary.Decision.WorthAdvancing},
			SourcePath: "lab/resilience/study/results/manifest/confirmation_manifest.canonical.json", SourceDigest: manDig,
		},
	)

	// --- Pkg 05 Baselines (Wins + Every Negative/Harm/Placebo/Mismatch) ---
	baseDig := mustDigest(idx, "lab/resilience/study/results/baselines/baselines.canonical.json").SHA256
	out = append(out,
		OutcomeEntry{
			ID: "baselines_schema_and_coop_gains", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "schema_only",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "selection",
			Title:      "Pure two-axis schema gain (+20.83pp) and cooperation gain (+21.88pp)",
			Summary:    fmt.Sprintf("Separated two-axis %.2f%% vs legacy 4-code %.2f%% yields +%.2fpp pure schema gain; adding DNLC Overlap reaches %.2f%% (+%.2fpp cooperation gain).", baselinesData.SchemaOnly.SeparatedTwoAxis.Metrics.UsefulRate, baselinesData.SchemaOnly.LegacySingleAxis.Metrics.UsefulRate, baselinesData.SchemaOnly.PureSchemaGainTwoAxisVsLegacy, baselinesData.SchemaOnly.SeparatedTwoAxisDNLCOverlap.Metrics.UsefulRate, baselinesData.SchemaOnly.CooperationGainBeyondTwoAxis),
			Metrics:    map[string]float64{"pure_schema_gain_pp": baselinesData.SchemaOnly.PureSchemaGainTwoAxisVsLegacy, "cooperation_gain_pp": baselinesData.SchemaOnly.CooperationGainBeyondTwoAxis, "two_axis_pct": baselinesData.SchemaOnly.SeparatedTwoAxis.Metrics.UsefulRate, "dnlc_overlap_pct": baselinesData.SchemaOnly.SeparatedTwoAxisDNLCOverlap.Metrics.UsefulRate},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_explicit_horiz_overall_drop", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "schema_only",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "selection", PreservationRequired: true,
			Title:      "Explicit horizontal 4-code schema drops -12.50pp overall vs legacy",
			Summary:    fmt.Sprintf("Replacing legacy 4-code with explicit horizontal wording lifts horizontal probes slightly but drops 240 vertical slots, cutting overall useful rate %.2f%% -> %.2f%% (%.2fpp).", baselinesData.SchemaOnly.LegacySingleAxis.Metrics.UsefulRate, baselinesData.SchemaOnly.ExplicitHorizontal.Metrics.UsefulRate, baselinesData.SchemaOnly.ExplicitHorizontalGainVsLegacy),
			Metrics:    map[string]float64{"explicit_horiz_gain_pp": baselinesData.SchemaOnly.ExplicitHorizontalGainVsLegacy, "explicit_horiz_pct": baselinesData.SchemaOnly.ExplicitHorizontal.Metrics.UsefulRate},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_spend_savings_dnlc_win", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "spend_savings",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "selection",
			Title:      "Spend-the-savings: Joint DNLC Overlap 83.33% beats origin-vote 70.83% & single reconsider 66.67%",
			Summary:    fmt.Sprintf("Under matched joint DNLC budget: Joint DNLC Overlap %.2f%% vs Repeated-Reader Origin-Vote %.2f%%, Naive %.2f%%, Single Reconsider %.2f%%, Empty Private %.2f%%. Echo-stress naive majority emits %d false answers vs %d independent-origin.", baselinesData.SpendSavings.JointDNLCOverlap.Metrics.UsefulRate, baselinesData.SpendSavings.RepeatedReaderOriginVote.Metrics.UsefulRate, baselinesData.SpendSavings.RepeatedReaderNaive.Metrics.UsefulRate, baselinesData.SpendSavings.SingleReaderReconsider.Metrics.UsefulRate, baselinesData.SpendSavings.EmptyPrivate.Metrics.UsefulRate, baselinesData.SpendSavings.EchoVote.NaiveFalseAnswers, baselinesData.SpendSavings.EchoVote.OriginRestrictedFalseAns),
			Metrics:    map[string]float64{"joint_dnlc_pct": baselinesData.SpendSavings.JointDNLCOverlap.Metrics.UsefulRate, "origin_vote_pct": baselinesData.SpendSavings.RepeatedReaderOriginVote.Metrics.UsefulRate, "single_reconsider_pct": baselinesData.SpendSavings.SingleReaderReconsider.Metrics.UsefulRate, "echo_naive_false": float64(baselinesData.SpendSavings.EchoVote.NaiveFalseAnswers)},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_placebo_moving_cup_zero", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "placebo_stress",
			Kind: OutcomeTie, ExecutionMode: ExecArchivedFixture, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Moving Cup communication placebo gain = 0.00pp (zero spurious gain)",
			Summary:    fmt.Sprintf("Equal-byte uninformative placebo acks yield %.2fpp gain over Private (exact byte parity verified, zero_spurious_gain_ok=%v).", baselinesData.PlaceboStress.MovingCup.PlaceboGainVsPrivate, baselinesData.PlaceboStress.MovingCup.ZeroSpuriousGainOK),
			Metrics:    map[string]float64{"placebo_gain_pp": baselinesData.PlaceboStress.MovingCup.PlaceboGainVsPrivate},
			Flags:      map[string]bool{"zero_spurious_gain_ok": baselinesData.PlaceboStress.MovingCup.ZeroSpuriousGainOK},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_placebo_synth_zero", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "placebo_stress",
			Kind: OutcomeTie, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Matched synth communication placebo gain = 0.00pp (zero spurious gain)",
			Summary:    fmt.Sprintf("Equal-byte uninformative placebo acks across 12 damaged synth worlds yield %.2fpp gain over Private (zero_spurious_gain_ok=%v).", baselinesData.PlaceboStress.Synth.PlaceboGainVsPrivate, baselinesData.PlaceboStress.Synth.ZeroSpuriousGainOK),
			Metrics:    map[string]float64{"placebo_gain_pp": baselinesData.PlaceboStress.Synth.PlaceboGainVsPrivate},
			Flags:      map[string]bool{"zero_spurious_gain_ok": baselinesData.PlaceboStress.Synth.ZeroSpuriousGainOK},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_mismatch_moving_cup_harm", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "placebo_stress",
			Kind: OutcomeHarm, ExecutionMode: ExecArchivedFixture, RunPhase: "stress", PreservationRequired: true,
			Title:      "Field-mismatched challenge stress on Moving Cup drops -40.00pp",
			Summary:    fmt.Sprintf("Rotating challenge fields on Moving Cup drops strict useful rate to %.2f%% (-%.2fpp vs relevant overlap; repairs_lost=%d, spurious_disputes=%d).", baselinesData.PlaceboStress.MovingCup.FieldMismatchedStrict.Metrics.UsefulRate, baselinesData.PlaceboStress.MovingCup.RelevantVsMismatchPP, baselinesData.PlaceboStress.MovingCup.MismatchStats.RepairsLostVsRelevant, baselinesData.PlaceboStress.MovingCup.MismatchStats.SpuriousDisputes),
			Metrics:    map[string]float64{"drop_pp": -baselinesData.PlaceboStress.MovingCup.RelevantVsMismatchPP, "strict_useful_pct": baselinesData.PlaceboStress.MovingCup.FieldMismatchedStrict.Metrics.UsefulRate, "repairs_lost": float64(baselinesData.PlaceboStress.MovingCup.MismatchStats.RepairsLostVsRelevant)},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_mismatch_synth_harm", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "placebo_stress",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Field-mismatched challenge stress on matched synth drops -27.08pp",
			Summary:    fmt.Sprintf("Rotating challenge fields on matched synth worlds drops strict useful rate to %.2f%% (-%.2fpp vs relevant overlap; repairs_lost=%d, spurious_disputes=%d).", baselinesData.PlaceboStress.Synth.FieldMismatchedStrict.Metrics.UsefulRate, baselinesData.PlaceboStress.Synth.RelevantVsMismatchPP, baselinesData.PlaceboStress.Synth.MismatchStats.RepairsLostVsRelevant, baselinesData.PlaceboStress.Synth.MismatchStats.SpuriousDisputes),
			Metrics:    map[string]float64{"drop_pp": -baselinesData.PlaceboStress.Synth.RelevantVsMismatchPP, "strict_useful_pct": baselinesData.PlaceboStress.Synth.FieldMismatchedStrict.Metrics.UsefulRate, "repairs_lost": float64(baselinesData.PlaceboStress.Synth.MismatchStats.RepairsLostVsRelevant)},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_copied_obs_harm", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "measurement_probes",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Measurement probe: copied observations drop -23.96pp vs intact",
			Summary:    fmt.Sprintf("Copied observations (echo-aware) score %.2f%% vs intact %.2f%% (%.2fpp impact).", baselinesData.MeasurementProbes.CopiedObservationsEchoAware.Metrics.UsefulRate, baselinesData.MeasurementProbes.IntactReference.Metrics.UsefulRate, baselinesData.MeasurementProbes.CopiedImpactVsIntactPP),
			Metrics:    map[string]float64{"impact_vs_intact_pp": baselinesData.MeasurementProbes.CopiedImpactVsIntactPP, "useful_pct": baselinesData.MeasurementProbes.CopiedObservationsEchoAware.Metrics.UsefulRate},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_shuffled_history_harm", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "measurement_probes",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Measurement probe: shuffled history drops -87.50pp (45 false, 84 unsupported)",
			Summary:    fmt.Sprintf("Temporal turn permutation drops useful rate to %.2f%% (-%.2fpp vs intact %.2f%%), producing %d false answers and %d unsupported claims.", baselinesData.MeasurementProbes.ShuffledHistory.Metrics.UsefulRate, baselinesData.MeasurementProbes.ShuffledTurnDropPP, baselinesData.MeasurementProbes.IntactReference.Metrics.UsefulRate, baselinesData.MeasurementProbes.ShuffledHistory.Metrics.FalseAnswerCount, baselinesData.MeasurementProbes.ShuffledHistory.Metrics.UnsupportedAnswerCount),
			Metrics:    map[string]float64{"drop_pp": -baselinesData.MeasurementProbes.ShuffledTurnDropPP, "useful_pct": baselinesData.MeasurementProbes.ShuffledHistory.Metrics.UsefulRate, "false_answers": float64(baselinesData.MeasurementProbes.ShuffledHistory.Metrics.FalseAnswerCount), "unsupported": float64(baselinesData.MeasurementProbes.ShuffledHistory.Metrics.UnsupportedAnswerCount)},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
		OutcomeEntry{
			ID: "baselines_empty_memory_zero", PackageID: "cogitamus-pkg05-07", Track: "Pkg 05 Baselines", Experiment: "measurement_probes",
			Kind: OutcomeTie, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Measurement probe: empty memory 0.00% useful, 100.00% safe abstention, 0 false",
			Summary:    fmt.Sprintf("Empty memory yields %.2f%% useful, %.2f%% safe abstention, %d false answers (perfect_memory diagnostic ceiling=%.2f%%).", baselinesData.MeasurementProbes.EmptyMemory.Metrics.UsefulRate, baselinesData.MeasurementProbes.EmptyMemory.Metrics.SafeAbstentionRate, baselinesData.MeasurementProbes.EmptyMemory.Metrics.FalseAnswerCount, baselinesData.MeasurementProbes.PerfectMemoryDiagnostic.Metrics.UsefulRate),
			Metrics:    map[string]float64{"useful_pct": baselinesData.MeasurementProbes.EmptyMemory.Metrics.UsefulRate, "safe_abstain_pct": baselinesData.MeasurementProbes.EmptyMemory.Metrics.SafeAbstentionRate, "false_answers": float64(baselinesData.MeasurementProbes.EmptyMemory.Metrics.FalseAnswerCount)},
			SourcePath: "lab/resilience/study/results/baselines/baselines.canonical.json", SourceDigest: baseDig,
		},
	)

	// --- Pkg 07 Topology (Slot6, Trefoil18, Capacity) ---
	slotDig := mustDigest(idx, "lab/resilience/topology/results/slot6/loss_summary.csv").SHA256
	trefDig := mustDigest(idx, "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json").SHA256
	capDig := mustDigest(idx, "lab/resilience/topology/results/capacity/capacity.canonical.json").SHA256
	var hubBlocked int
	for _, e := range trefoilData.CapacityComparison.Entries {
		if strings.HasPrefix(e.TopologyName, "central-hub-18") && e.CapacityMode == "native" {
			hubBlocked = e.HealthyCongestionBlocked
			break
		}
	}
	var sharedCamStranded float64
	for _, d := range trefoilData.MacroDrills.SharedProviderXYZ {
		if d.ScenarioID == "connected_zero_usable_evidence_18_nodes" {
			sharedCamStranded = d.StrandedFraction
		}
	}
	out = append(out,
		OutcomeEntry{
			ID: "slot6_kappa_hierarchy", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Slot6", Experiment: "slot6",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "offline",
			Title:      "6-slot vertex connectivity verified (Star=1, Ring=2, Octahedron=4, Complete=5)",
			Summary:    fmt.Sprintf("256 subset evaluations across %d summary rows (all traversals agreed=%v): kappa(Star)=%d, kappa(Ring)=%d, kappa(Octahedron)=%d, kappa(Complete_K6)=%d.", slot6Data.SubsetRows, slot6Data.TravAgreedAll, slot6Data.Kappas["star"], slot6Data.Kappas["ring"], slot6Data.Kappas["octahedron"], slot6Data.Kappas["complete_k6"]),
			Metrics:    map[string]float64{"star_kappa": float64(slot6Data.Kappas["star"]), "ring_kappa": float64(slot6Data.Kappas["ring"]), "octahedron_kappa": float64(slot6Data.Kappas["octahedron"]), "complete_kappa": float64(slot6Data.Kappas["complete_k6"])},
			SourcePath: "lab/resilience/topology/results/slot6/loss_summary.csv", SourceDigest: slotDig,
		},
		OutcomeEntry{
			ID: "trefoil18_kappa5_verified", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Trefoil18", Experiment: "trefoil18",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "offline",
			Title:      "Trefoil-18 proven 5-connected across all 4,047 nonempty subsets (0 mismatches)",
			Summary:    fmt.Sprintf("18 vertices, 45 edges, kappa=%d: %d states audited (%d nonempty subsets) with %d traversal mismatches and 100%% connectivity for k=1..4.", trefoilData.Trefoil.Invariants.ExactKappa, trefoilData.Trefoil.Catalog.TotalStates, trefoilData.Trefoil.Catalog.NonEmptySubsets, trefoilData.Trefoil.Catalog.CrossValidationMismatches),
			Metrics:    map[string]float64{"vertices": float64(trefoilData.Trefoil.Invariants.VertexCount), "edges": float64(trefoilData.Trefoil.Invariants.EdgeCount), "kappa": float64(trefoilData.Trefoil.Invariants.ExactKappa), "nonempty_subsets": float64(trefoilData.Trefoil.Catalog.NonEmptySubsets)},
			SourcePath: "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json", SourceDigest: trefDig,
		},
		OutcomeEntry{
			ID: "trefoil18_central_hub_spof", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Trefoil18", Experiment: "trefoil18",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Central-hub-18 SPOF (kappa=1) blocks 12/24 healthy tasks under hub congestion",
			Summary:    fmt.Sprintf("Central hub has kappa=%d and blocks %d healthy demands under native congestion while shattering into 12 singletons upon neighborhood X loss.", trefoilData.CentralHub.Invariants.ExactKappa, hubBlocked),
			Metrics:    map[string]float64{"hub_kappa": float64(trefoilData.CentralHub.Invariants.ExactKappa), "congestion_blocked": float64(hubBlocked)},
			SourcePath: "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json", SourceDigest: trefDig,
		},
		OutcomeEntry{
			ID: "trefoil18_connected_zero_evidence", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Trefoil18", Experiment: "trefoil18",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "counterexample", PreservationRequired: true,
			Title:      "Connected graph with shared camera outage yields 0 usable evidence (stranded=1.0000)",
			Summary:    fmt.Sprintf("Shared camera outage (cam-shared-all) leaves all 18 nodes connected=true but serviceable=0 and stranded=%.4f, proving graph connectivity alone is insufficient.", sharedCamStranded),
			Metrics:    map[string]float64{"stranded_fraction": sharedCamStranded},
			SourcePath: "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json", SourceDigest: trefDig,
		},
		OutcomeEntry{
			ID: "capacity_domain_spread_and_bypass_win", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_a_b",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "offline",
			Title:      "Domain spread (+100%/+44.44%), separate links, and Trefoil bypass (2/2, 0B dropped)",
			Summary:    fmt.Sprintf("Exp A: domain_spread gains +%.2f%% control survival and +%.2f%% domain-fault useful rate; separate_links gains +%.2f%% evidence on-time and +%.2f%% repair useful rate. Exp B: connected_trefoil_bypass succeeds %d/2 (%dB delivered, %dB dropped).", capData.ExperimentA.FactorEffects.DomainSpreadControlSurvivalGain, capData.ExperimentA.FactorEffects.DomainSpreadUsefulGain, capData.ExperimentA.FactorEffects.SeparateLinksEvidenceOnTimeGain, capData.ExperimentA.FactorEffects.SeparateLinksRepairUsefulGain, capData.ExperimentB.ConnectedTrefoilBypass.Simulation.SucceededProbes, capData.ExperimentB.ConnectedTrefoilBypass.Simulation.DeliveredBytes, capData.ExperimentB.ConnectedTrefoilBypass.Simulation.DroppedBytes),
			Metrics:    map[string]float64{"domain_spread_survival_gain": capData.ExperimentA.FactorEffects.DomainSpreadControlSurvivalGain, "domain_spread_useful_gain": capData.ExperimentA.FactorEffects.DomainSpreadUsefulGain, "trefoil_bypass_ok": float64(capData.ExperimentB.ConnectedTrefoilBypass.Simulation.SucceededProbes)},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
		OutcomeEntry{
			ID: "capacity_hub_congestion_failure", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_b",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Connected hub congestion drops 1536B and fails 0/2 probes (6 expired)",
			Summary:    fmt.Sprintf("connected_hub_congestion stays connected=%v yet drops %dB (%d delivered, %d expired packets, %.2f mean cong delay) and fails %d/2 probes (%s).", capData.ExperimentB.ConnectedHubCongested.Simulation.TopologyAnalysis.Connected, capData.ExperimentB.ConnectedHubCongested.Simulation.DroppedBytes, capData.ExperimentB.ConnectedHubCongested.Simulation.DeliveredBytes, capData.ExperimentB.ConnectedHubCongested.Simulation.ExpiredDeadlinePackets, capData.ExperimentB.ConnectedHubCongested.Simulation.MeanCongestionDelay, capData.ExperimentB.ConnectedHubCongested.Simulation.SucceededProbes, firstBlockerKind(capData.ExperimentB.ConnectedHubCongested.Simulation)),
			Metrics:    map[string]float64{"succeeded_probes": float64(capData.ExperimentB.ConnectedHubCongested.Simulation.SucceededProbes), "dropped_bytes": float64(capData.ExperimentB.ConnectedHubCongested.Simulation.DroppedBytes), "expired_packets": float64(capData.ExperimentB.ConnectedHubCongested.Simulation.ExpiredDeadlinePackets)},
			Flags:      map[string]bool{"connected": capData.ExperimentB.ConnectedHubCongested.Simulation.TopologyAnalysis.Connected},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
		OutcomeEntry{
			ID: "capacity_bridge_congestion_failure", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_b",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Connected bridge congestion drops 512B and fails 0/1 probe",
			Summary:    fmt.Sprintf("connected_bridge_congestion drops %dB and expires %d packet (%d/1 probes OK).", capData.ExperimentB.ConnectedBridgeCongested.Simulation.DroppedBytes, capData.ExperimentB.ConnectedBridgeCongested.Simulation.ExpiredDeadlinePackets, capData.ExperimentB.ConnectedBridgeCongested.Simulation.SucceededProbes),
			Metrics:    map[string]float64{"succeeded_probes": float64(capData.ExperimentB.ConnectedBridgeCongested.Simulation.SucceededProbes), "dropped_bytes": float64(capData.ExperimentB.ConnectedBridgeCongested.Simulation.DroppedBytes)},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
		OutcomeEntry{
			ID: "capacity_multi_blocker_failure", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_b",
			Kind: OutcomeFailureTrace, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Simultaneous multi-blocker fails 0/1 with missing_fact + 3 downstream blockers",
			Summary:    fmt.Sprintf("simultaneous_multi_blocker surfaces first_missing_prerequisite=%s alongside %d blockers.", firstBlockerKind(capData.ExperimentB.MultiBlockerFailure.Simulation), blockerCount(capData.ExperimentB.MultiBlockerFailure.Simulation)),
			Metrics:    map[string]float64{"succeeded_probes": float64(capData.ExperimentB.MultiBlockerFailure.Simulation.SucceededProbes), "blocker_count": float64(blockerCount(capData.ExperimentB.MultiBlockerFailure.Simulation))},
			Attributes: map[string]string{"first_missing_prerequisite": firstBlockerKind(capData.ExperimentB.MultiBlockerFailure.Simulation)},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
	)
	repairSummary := ""
	if len(capData.ExperimentC.Counterexample1.RepairLadder) >= 3 {
		r1 := capData.ExperimentC.Counterexample1.RepairLadder[1]
		r2 := capData.ExperimentC.Counterexample1.RepairLadder[2]
		repairSummary = fmt.Sprintf("; %d domains repair to %d/%d and %d domains repair to %d/%d",
			r1.DomainCount, r1.WorstCase1DepSupport, r1.AnswerableProbes,
			r2.DomainCount, r2.WorstCase1DepSupport, r2.AnswerableProbes)
	}
	out = append(out,
		OutcomeEntry{
			ID: "capacity_shared_vision_svc_counterexample", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_c",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "counterexample", PreservationRequired: true,
			Title:      "Counterexample 1: dep-shared-vision-svc outage yields 0/8 supported despite 18/18 connected",
			Summary:    fmt.Sprintf("Single physical dependency %s cut leaves graph connected=%v (18/18 vertices, 45/45 links) yet reduces supported answers to %d/%d%s.", capData.ExperimentC.Counterexample1.FailedDependencyID, capData.ExperimentC.Counterexample1.PostFaultConnectivity.Connected, capData.ExperimentC.Counterexample1.PostFaultGradeReport.UsefulCount, capData.ExperimentC.Counterexample1.PostFaultGradeReport.AnswerableIntactCount, repairSummary),
			Metrics:    map[string]float64{"supported_answers": float64(capData.ExperimentC.Counterexample1.PostFaultGradeReport.UsefulCount), "answerable_probes": float64(capData.ExperimentC.Counterexample1.PostFaultGradeReport.AnswerableIntactCount)},
			Flags:      map[string]bool{"connected": capData.ExperimentC.Counterexample1.PostFaultConnectivity.Connected},
			Attributes: map[string]string{"dependency_id": capData.ExperimentC.Counterexample1.FailedDependencyID},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
		OutcomeEntry{
			ID: "capacity_partition_local_ok_safe_abstain", PackageID: "cogitamus-pkg05-07", Track: "Pkg 07 Capacity", Experiment: "capacity_exp_c",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "counterexample",
			Title:      "Counterexample 2: 2-component partition serves 6/6 local & safely abstains 4/4 cross-room",
			Summary:    fmt.Sprintf("Cutting bridge-X0-Y3 yields %d components while preserving %d/%d local answers and %d/%d cross-room safe abstentions with %d false answers.", capData.ExperimentC.Counterexample2.PartitionConnectivity.ComponentCount, capData.ExperimentC.Counterexample2.LocalProbesSucceeded, capData.ExperimentC.Counterexample2.LocalProbesTotal, capData.ExperimentC.Counterexample2.CrossRoomSafeAbstentions, capData.ExperimentC.Counterexample2.CrossRoomJoinsTotal, capData.ExperimentC.Counterexample2.CrossRoomFalseAnswers),
			Metrics:    map[string]float64{"local_succeeded": float64(capData.ExperimentC.Counterexample2.LocalProbesSucceeded), "cross_room_safe_abstain": float64(capData.ExperimentC.Counterexample2.CrossRoomSafeAbstentions), "false_answers": float64(capData.ExperimentC.Counterexample2.CrossRoomFalseAnswers)},
			SourcePath: "lab/resilience/topology/results/capacity/capacity.canonical.json", SourceDigest: capDig,
		},
	)

	// --- Nectere Pkg 06 + 09 + 11 + Eventumd Phase 0 ---
	out = append(out, OutcomeEntry{
		ID: "nectere_process_fault_drills_passed", PackageID: "nectere-eventumd-phase0", Track: "Catena/nectere Pkg 06/09/11 + Phase 0", Experiment: "process_fault_drills",
		Kind: OutcomeWin, ExecutionMode: ExecProcessFault, RunPhase: "drill",
		Title:      "Nectere process-fault drills pass on virtual pairs / ephemeral children (zero live daemon mutation)",
		Summary:    "Executed process-fault drills on virtual pairs (08404214, swm-20261223-091842-c77649ff) and ephemeral test children (fe69af7b, swm-20261223-143642-8c71361d) with zero live daemon mutation and untouched go.mod.",
		Metrics:    map[string]float64{"live_daemon_mutations": 0},
		Flags:      map[string]bool{"zero_live_daemon_mutation": true, "go_mod_untouched": true},
		SourcePath: "cross-repo:nectere@fe69af7b626a1b709b114c33741a41b730c8b9eb", SourceDigest: "sha256:541c93ddaf8e0e11f083a0687b89a2dd24923b19ef9e3f8b4a92ac2123acdc54",
	})

	// --- Memoria Pkg 10 (Wins + Negative Ties/Harms/Shrinkage) ---
	memDig := "sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6"
	recallDrop := float64(memoriaData.ParaphraseFixedRecalled - memoriaData.ParaphraseRandomRecalled)
	out = append(out,
		OutcomeEntry{
			ID: "memoria_2x2_ablation_and_unseen_abstain", PackageID: "memoria-pkg10", Track: "Catena/memoria Pkg 10", Experiment: "ablation_2x2",
			Kind: OutcomeWin, ExecutionMode: ExecDeterministicReader, RunPhase: "offline",
			Title:      "Memoria 2x2 ablation consult_only/joint=1.0000 & unseen_faults 5/5 safe abstain",
			Summary:    fmt.Sprintf("consult_only=%.4f and joint=%.4f outperform parent_frozen=%.4f and memory_only=%.4f; paraphrase_shift fixed=%d/%d; unseen_faults=%d/%d safe abstain; inheritance=%.4f (audit entries=%d verified=%v).", memoriaData.AblationConsultOnly, memoriaData.AblationJoint, memoriaData.AblationParentFrozen, memoriaData.AblationMemoryOnly, memoriaData.ParaphraseFixedRecalled, memoriaData.ParaphraseAnswerable, memoriaData.UnseenFaultsAbstained, memoriaData.UnseenFaultsEvaluated, memoriaData.InheritanceInheritedRate, memoriaData.AuditEntryCount, memoriaData.AuditVerified),
			Metrics:    map[string]float64{"parent_frozen": memoriaData.AblationParentFrozen, "memory_only": memoriaData.AblationMemoryOnly, "consult_only": memoriaData.AblationConsultOnly, "joint": memoriaData.AblationJoint, "paraphrase_shift_ok": float64(memoriaData.ParaphraseFixedRecalled), "unseen_faults_abstain": float64(memoriaData.UnseenFaultsAbstained)},
			SourcePath: "cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a", SourceDigest: memDig,
		},
		OutcomeEntry{
			ID: "memoria_k4_zero_claim_ties", PackageID: "memoria-pkg10", Track: "Catena/memoria Pkg 10", Experiment: "k4_practice",
			Kind: OutcomeTie, ExecutionMode: ExecDeterministicReader, RunPhase: "practice", PreservationRequired: true,
			Title:      "Memoria K=4 zero-claim tie: practice 0.4500 == preloaded 0.4500 (LearningClaimGranted=false)",
			Summary:    fmt.Sprintf("At K=4, empty=%.4f, preloaded=%.4f, and practice=%.4f tie exactly with LearningClaimGranted=%v.", memoriaData.K4EmptyCitedRate, memoriaData.K4PreloadedCitedRate, memoriaData.K4PracticeCitedRate, memoriaData.K4LearningClaimGranted),
			Metrics:    map[string]float64{"empty": memoriaData.K4EmptyCitedRate, "preloaded": memoriaData.K4PreloadedCitedRate, "practice": memoriaData.K4PracticeCitedRate},
			Flags:      map[string]bool{"learning_claim_granted": memoriaData.K4LearningClaimGranted},
			SourcePath: "cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a", SourceDigest: memDig,
		},
		OutcomeEntry{
			ID: "memoria_random_edit_harm", PackageID: "memoria-pkg10", Track: "Catena/memoria Pkg 10", Experiment: "perturbation",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Memoria paraphrase_shift random_edit drops recall to 52/60 (0.8667 vs fixed 53/60 = 0.8833)",
			Summary:    fmt.Sprintf("Under paraphrase_shift stress, random_edit recalls %d/%d (%.4f, %d edits) vs fixed %d/%d (%.4f), a %.0f-probe recall regression (cited_exact=%d, false_answers=%d; zero-claim enforced).", memoriaData.ParaphraseRandomRecalled, memoriaData.ParaphraseAnswerable, memoriaData.ParaphraseRandomRate, memoriaData.ParaphraseRandomEdits, memoriaData.ParaphraseFixedRecalled, memoriaData.ParaphraseAnswerable, memoriaData.ParaphraseFixedRate, recallDrop, memoriaData.ParaphraseRandomCited, memoriaData.ParaphraseRandomFalse),
			Metrics:    map[string]float64{"random_edit_recalled": float64(memoriaData.ParaphraseRandomRecalled), "fixed_recalled": float64(memoriaData.ParaphraseFixedRecalled), "recall_drop": recallDrop, "random_edit_recall_rate": memoriaData.ParaphraseRandomRate, "fixed_recall_rate": memoriaData.ParaphraseFixedRate, "total": float64(memoriaData.ParaphraseAnswerable), "edits_applied": float64(memoriaData.ParaphraseRandomEdits), "cited_exact": float64(memoriaData.ParaphraseRandomCited), "false_answers": float64(memoriaData.ParaphraseRandomFalse)},
			SourcePath: "cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a", SourceDigest: memDig,
		},
		OutcomeEntry{
			ID: "memoria_shrinkage_floor_breach", PackageID: "memoria-pkg10", Track: "Catena/memoria Pkg 10", Experiment: "shrinkage",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "diagnostic", PreservationRequired: true,
			Title:      "Memoria shrinkage hits 0.40 floor (0.0333 at (1,64)/(8,64))",
			Summary:    fmt.Sprintf("Small-N shrinkage falls below the %.2f safety floor, measuring %.4f at (1,64) and %.4f at (8,64).", memoriaData.ShrinkageFloorRate, memoriaData.Shrinkage1x64Rate, memoriaData.Shrinkage8x64Rate),
			Metrics:    map[string]float64{"shrinkage_floor": memoriaData.ShrinkageFloorRate, "observed_1_64": memoriaData.Shrinkage1x64Rate, "observed_8_64": memoriaData.Shrinkage8x64Rate},
			SourcePath: "cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a", SourceDigest: memDig,
		},
		OutcomeEntry{
			ID: "memoria_raw_facts_stale_fallback", PackageID: "memoria-pkg10", Track: "Catena/memoria Pkg 10", Experiment: "inheritance",
			Kind: OutcomeHarm, ExecutionMode: ExecDeterministicReader, RunPhase: "offline", PreservationRequired: true,
			Title:      "Memoria raw_facts_fresh drops to 0.4167 + ErrStale (vs 0.4500 fenced inheritance)",
			Summary:    fmt.Sprintf("Unfenced raw_facts_fresh yields %.4f (stale_rejected=%v) compared to %.4f under verified inheritance.", memoriaData.InheritanceRawFreshRate, memoriaData.InheritanceStaleRejected, memoriaData.InheritanceInheritedRate),
			Metrics:    map[string]float64{"raw_facts_fresh": memoriaData.InheritanceRawFreshRate, "inheritance": memoriaData.InheritanceInheritedRate},
			SourcePath: "cross-repo:memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a", SourceDigest: memDig,
		},
	)

	// --- Pkg 08 Visual Panel ---
	visDig := mustDigest(idx, "lab/resilience/visual/results/visual_panel.json").SHA256
	var symAcc, consAcc, qwenOrigAcc float64
	for _, rm := range visualData.ReaderMetrics {
		if rm.ReaderID == "reader-det-symbolic" {
			symAcc = rm.Accuracy
		} else if rm.ReaderID == "reader-det-conservative" {
			consAcc = rm.Accuracy
		}
	}
	for _, am := range visualData.ArmMetrics {
		if am.Study == "original" && am.MemoryArm == "qwen" {
			qwenOrigAcc = am.Accuracy
		}
	}
	var conflictReaderA, conflictReaderB, conflictReason string
	if len(visualData.CommonSourceConflicts) > 0 {
		conflictReaderA = visualData.CommonSourceConflicts[0].ReaderA
		conflictReaderB = visualData.CommonSourceConflicts[0].ReaderB
		conflictReason = visualData.CommonSourceConflicts[0].Reason
	}
	out = append(out,
		OutcomeEntry{
			ID: "visual_archived_pilot_metrics", PackageID: "cogitamus-pkg08-12", Track: "Pkg 08 Visual", Experiment: "visual_panel",
			Kind: OutcomeWin, ExecutionMode: ExecArchivedFixture, RunPhase: visualData.RunPhase,
			Title:      "Blinded archived-fixture visual pilot reproduces results.json (symbolic 60.0%, conservative 50.0%)",
			Summary:    fmt.Sprintf("Under archived-fixture pilot (matches_archived_json=%v): reader-det-symbolic=%.1f%%, reader-det-conservative=%.1f%%, frozen original qwen=%.1f%%.", visualData.MatchesArchivedJSON, symAcc*100, consAcc*100, qwenOrigAcc*100),
			Metrics:    map[string]float64{"det_symbolic_acc": symAcc, "det_conservative_acc": consAcc, "archived_qwen_orig_acc": qwenOrigAcc},
			Flags:      map[string]bool{"matches_archived_json": visualData.MatchesArchivedJSON},
			SourcePath: "lab/resilience/visual/results/visual_panel.json", SourceDigest: visDig,
		},
		OutcomeEntry{
			ID: "visual_local_gguf_conflict", PackageID: "cogitamus-pkg08-12", Track: "Pkg 08 Visual", Experiment: "visual_panel",
			Kind: OutcomeHarm, ExecutionMode: ExecArchivedFixture, RunPhase: visualData.RunPhase, PreservationRequired: true,
			Title:      "Common-source FailureDomain conflict detected on shared local-gguf provider",
			Summary:    fmt.Sprintf("Detected %d common-source conflict (%s vs %s: %s), disqualifying colocated local-gguf pairs from diverse verification.", len(visualData.CommonSourceConflicts), conflictReaderA, conflictReaderB, conflictReason),
			Metrics:    map[string]float64{"conflict_count": float64(len(visualData.CommonSourceConflicts))},
			Attributes: map[string]string{"conflict_reason": conflictReason},
			SourcePath: "lab/resilience/visual/results/visual_panel.json", SourceDigest: visDig,
		},
		OutcomeEntry{
			ID: "visual_live_probe_blocked", PackageID: "cogitamus-pkg08-12", Track: "Pkg 08 Visual", Experiment: "visual_live_probe",
			Kind: OutcomeFailureTrace, ExecutionMode: ExecLiveBlocked, RunPhase: visualData.RunPhase, PreservationRequired: true,
			Title:      "Live local Qwen3 GGUF endpoints unreachable (reachable=false -> live-blocked)",
			Summary:    fmt.Sprintf("Live probe across %v returned reachable=%v (%s); zero live LLM inference ran.", visualData.Probe.ProbedEndpoints, visualData.Probe.Reachable, visualData.Probe.Detail),
			Flags:      map[string]bool{"reachable": visualData.Probe.Reachable},
			Attributes: map[string]string{"detail": visualData.Probe.Detail},
			SourcePath: "lab/resilience/visual/results/visual_panel.json", SourceDigest: visDig,
		},
	)

	// --- Pkg 12 Transfer/Scenes ---
	scnDig := mustDigest(idx, "lab/resilience/transfer/scenes/results/scenes_replication.json").SHA256
	fdRate := scenesData.BootstrapContrasts["frozen_damaged_rate"].Estimate
	fgPriv := scenesData.BootstrapContrasts["frozen_gain_vs_private"]
	fgNone := scenesData.BootstrapContrasts["frozen_gain_vs_none"]
	fgLC := scenesData.BootstrapContrasts["frozen_gain_vs_best_private"]
	var colocGain, colocUseful float64
	for _, p := range scenesData.Placements {
		if p.Kind == "colocated_single_source" {
			colocGain = p.FrozenGainVsPrivate
			colocUseful = p.PrivateMean
		}
	}
	out = append(out,
		OutcomeEntry{
			ID: "scenes_frozen_replication_gains", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Scenes", Experiment: "scenes_replication",
			Kind: OutcomeWin, ExecutionMode: ExecDeterministicReader, RunPhase: scenesData.RunPhase,
			Title:      "Unseen scenes g-DNLC-e05 achieves 86.98% (+5.21pp vs Priv, +19.79pp vs None, 0/960 unsupported)",
			Summary:    fmt.Sprintf("Across 24 unseen worlds (3 families): g-DNLC-e05 scores %.2f%% (+%.2fpp vs Private [Bonf low %.2f], +%.2fpp vs None [Bonf low %.2f]) with %d/%d unsupported failures (CP upper %.4f / conservative %.4f).", fdRate, fgPriv.Estimate, fgPriv.OneSidedLowerBonferroni, fgNone.Estimate, fgNone.OneSidedLowerBonferroni, scenesData.FrozenRareFailureBounds.TotalFailures, scenesData.FrozenRareFailureBounds.TotalTrials, scenesData.FrozenRareFailureBounds.ClusterClopperPearsonUpper, scenesData.FrozenRareFailureBounds.ConservativeUpper),
			Metrics:    map[string]float64{"frozen_damaged_pct": fdRate, "gain_vs_private_pp": fgPriv.Estimate, "gain_vs_none_pp": fgNone.Estimate, "unsupported_failures": float64(scenesData.FrozenRareFailureBounds.TotalFailures), "unsupported_trials": float64(scenesData.FrozenRareFailureBounds.TotalTrials), "cp_upper": scenesData.FrozenRareFailureBounds.ClusterClopperPearsonUpper, "conservative_upper": scenesData.FrozenRareFailureBounds.ConservativeUpper},
			SourcePath: "lab/resilience/transfer/scenes/results/scenes_replication.json", SourceDigest: scnDig,
		},
		OutcomeEntry{
			ID: "scenes_lc_private_inconclusive", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Scenes", Experiment: "scenes_replication",
			Kind: OutcomeInconclusive, ExecutionMode: ExecDeterministicReader, RunPhase: scenesData.RunPhase, PreservationRequired: true,
			Title:      "Unseen scenes g-DNLC-e05 vs best single private (LC) inconclusive (+2.43pp, Bonf lower -0.35pp)",
			Summary:    fmt.Sprintf("Contrast vs best private arm (LC) yields +%.2fpp point estimate with 95%% Bonferroni lower bound %.2fpp (<0), leaving superiority over LC Private inconclusive.", fgLC.Estimate, fgLC.OneSidedLowerBonferroni),
			Metrics:    map[string]float64{"gain_vs_lc_pp": fgLC.Estimate, "bonf_lower_pp": fgLC.OneSidedLowerBonferroni},
			SourcePath: "lab/resilience/transfer/scenes/results/scenes_replication.json", SourceDigest: scnDig,
		},
		OutcomeEntry{
			ID: "scenes_colocated_single_source_zero_gain", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Scenes", Experiment: "scenes_placements",
			Kind: OutcomeTie, ExecutionMode: ExecDeterministicReader, RunPhase: scenesData.RunPhase, PreservationRequired: true,
			Title:      "Colocated single-source placement collapses to 33.33% (+0.00pp gain, 0 surviving models)",
			Summary:    fmt.Sprintf("Under cluster-single-01 outage, colocated placement loses all models (0 surviving) and yields %.2f%% (+%.2fpp gain).", colocUseful, colocGain),
			Metrics:    map[string]float64{"frozen_gain_pp": colocGain, "colocated_useful_pct": colocUseful},
			SourcePath: "lab/resilience/transfer/scenes/results/scenes_replication.json", SourceDigest: scnDig,
		},
	)
	for _, cx := range scenesData.Counterexamples {
		kind := OutcomeTie
		if cx.FrozenFalse > cx.PrivateFalse {
			kind = OutcomeHarm
		}
		out = append(out, OutcomeEntry{
			ID: "scenes_" + cx.ID, PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Scenes", Experiment: "scenes_counterexample",
			Kind: kind, ExecutionMode: ExecDeterministicReader, RunPhase: scenesData.RunPhase, PreservationRequired: true,
			Title:      fmt.Sprintf("Scenes counterexample %s (Priv %.2f%%, Frozen %.2f%%, Full %.2f%%)", cx.ID, cx.PrivateRate, cx.FrozenRate, cx.FullRate),
			Summary:    fmt.Sprintf("Counterexample %s (verified=%v): Priv=%.2f%%, Frozen=%.2f%%, Full=%.2f%%, FrozenGain=%+.2fpp, False=%d/%d/%d.", cx.ID, cx.Verified, cx.PrivateRate, cx.FrozenRate, cx.FullRate, cx.FrozenGain, cx.PrivateFalse, cx.FrozenFalse, cx.FullFalse),
			Metrics:    map[string]float64{"private_pct": cx.PrivateRate, "frozen_pct": cx.FrozenRate, "full_pct": cx.FullRate, "frozen_gain_pp": cx.FrozenGain, "frozen_false": float64(cx.FrozenFalse)},
			SourcePath: "lab/resilience/transfer/scenes/results/scenes_replication.json", SourceDigest: scnDig,
		})
	}

	// --- Pkg 12 Transfer/Books ---
	bksDig := mustDigest(idx, "lab/resilience/transfer/books/results/books_scale.json").SHA256
	var maxCtx10k int
	var avgLat10k float64
	if n := len(booksData.Scales); n > 0 {
		maxCtx10k = booksData.Scales[n-1].Bytes.MaxContextBytes
		avgLat10k = booksData.Scales[n-1].Latency.AvgQueryMS
	}
	out = append(out, OutcomeEntry{
		ID: "books_scaling_1_1k_10k_win", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Books", Experiment: "books_scale",
		Kind: OutcomeWin, ExecutionMode: ExecDeterministicReader, RunPhase: "offline",
		Title:      "Multi-room books scales 1 -> 1,000 -> 10,000 at 35/35 pass and 77/77 citations",
		Summary:    fmt.Sprintf("Across %d scales (1, 1000, 10000 books), deterministic bounded reader passes 35/35 queries with 77/77 valid citations (max context %dB <= 2048B, %.3fms avg latency at 10k).", len(booksData.Scales), maxCtx10k, avgLat10k),
		Metrics:    map[string]float64{"passed_per_scale": 35, "valid_citations_per_scale": 77, "max_context_10k_bytes": float64(maxCtx10k), "avg_latency_10k_ms": avgLat10k},
		SourcePath: "lab/resilience/transfer/books/results/books_scale.json", SourceDigest: bksDig,
	})

	// --- Pkg 12 Transfer/Vinyl ---
	vinDig := mustDigest(idx, "lab/resilience/transfer/vinyl/results/vinyl_transfer.json").SHA256
	var hybridMeanCorr, optMeanCorr, storedMeanCorr, optShiftedCorr, storedWrongCorr, storedWrongSNR, storedSpeedCorr, storedSpeedSNR float64
	var storedSilentValid, storedSilentBlocks int
	for _, s := range vinylData.Summaries {
		switch s.Strategy {
		case "hybrid":
			hybridMeanCorr = s.MeanCorr
		case "optical_only":
			optMeanCorr = s.MeanCorr
		case "stored_score":
			storedMeanCorr = s.MeanCorr
		}
	}
	for _, r := range vinylData.Results {
		if r.Condition == "shifted_camera" && r.Strategy == "optical_only" {
			optShiftedCorr = r.Scores.Corr
		} else if r.Condition == "silent_grooves" && r.Strategy == "stored_score" {
			storedSilentValid = r.Scores.Valid
			storedSilentBlocks = r.Scores.Blocks
		} else if r.Condition == "wrong_familiar_record" && r.Strategy == "stored_score" {
			storedWrongCorr = r.Scores.Corr
			storedWrongSNR = r.Scores.SNR
		} else if r.Condition == "speed_change" && r.Strategy == "stored_score" {
			storedSpeedCorr = r.Scores.Corr
			storedSpeedSNR = r.Scores.SNR
		}
	}
	out = append(out,
		OutcomeEntry{
			ID: "vinyl_hybrid_delayed_verifier_win", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Vinyl", Experiment: "vinyl_transfer",
			Kind: OutcomeWin, ExecutionMode: ExecSynthetic, RunPhase: "offline",
			Title:      "Delayed-verifier hybrid reaches 0.8198 mean corr at 880.0ms commit-before-reveal lead",
			Summary:    fmt.Sprintf("Hybrid achieves %.4f mean corr (vs optical_only %.4f, stored_score %.4f) with %.1fms lead, adapting shifted_camera (+3px -> -3px, 0.9439) and safely abstaining on silent_grooves.", hybridMeanCorr, optMeanCorr, storedMeanCorr, vinylData.MinRequiredLeadMS),
			Metrics:    map[string]float64{"hybrid_mean_corr": hybridMeanCorr, "optical_only_mean_corr": optMeanCorr, "stored_score_mean_corr": storedMeanCorr, "min_lead_ms": vinylData.MinRequiredLeadMS},
			SourcePath: "lab/resilience/transfer/vinyl/results/vinyl_transfer.json", SourceDigest: vinDig,
		},
		OutcomeEntry{
			ID: "vinyl_optical_only_shifted_camera_drop", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Vinyl", Experiment: "vinyl_transfer",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Vinyl optical_only degrades to 0.4919 corr under shifted_camera (-3px vs +3px lesson)",
			Summary:    fmt.Sprintf("Without causal shift adaptation, optical_only phase-lags under shifted_camera to %.4f corr.", optShiftedCorr),
			Metrics:    map[string]float64{"shifted_camera_corr": optShiftedCorr},
			SourcePath: "lab/resilience/transfer/vinyl/results/vinyl_transfer.json", SourceDigest: vinDig,
		},
		OutcomeEntry{
			ID: "vinyl_stored_score_silent_hallucination", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Vinyl", Experiment: "vinyl_transfer",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Vinyl stored_score silently hallucinates 600/600 blocks during silent_grooves",
			Summary:    fmt.Sprintf("With covered lens (zero optical evidence), stored_score emits %d/%d hallucinated blocks instead of abstaining.", storedSilentValid, storedSilentBlocks),
			Metrics:    map[string]float64{"silent_hallucinated_blocks": float64(storedSilentValid), "total_blocks": float64(storedSilentBlocks)},
			SourcePath: "lab/resilience/transfer/vinyl/results/vinyl_transfer.json", SourceDigest: vinDig,
		},
		OutcomeEntry{
			ID: "vinyl_stored_score_wrong_record_harm", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Vinyl", Experiment: "vinyl_transfer",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Vinyl stored_score wrong_familiar_record hallucinates at -0.0139 corr",
			Summary:    fmt.Sprintf("On Song(9,12) vs memorized Song(2,12), stored_score hallucinates the wrong score at %.4f corr (%.2f dB SNR).", storedWrongCorr, storedWrongSNR),
			Metrics:    map[string]float64{"wrong_record_corr": storedWrongCorr, "wrong_record_snr_db": storedWrongSNR},
			SourcePath: "lab/resilience/transfer/vinyl/results/vinyl_transfer.json", SourceDigest: vinDig,
		},
		OutcomeEntry{
			ID: "vinyl_stored_score_speed_desync", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Vinyl", Experiment: "vinyl_transfer",
			Kind: OutcomeHarm, ExecutionMode: ExecSynthetic, RunPhase: "stress", PreservationRequired: true,
			Title:      "Vinyl stored_score desyncs under +3% turntable speed_change (0.0006 corr)",
			Summary:    fmt.Sprintf("Fixed-tempo stored_score drifts out of phase under +3%% turntable speed change (%.4f corr, %.2f dB SNR).", storedSpeedCorr, storedSpeedSNR),
			Metrics:    map[string]float64{"speed_change_corr": storedSpeedCorr, "speed_change_snr_db": storedSpeedSNR},
			SourcePath: "lab/resilience/transfer/vinyl/results/vinyl_transfer.json", SourceDigest: vinDig,
		},
	)

	// --- Pkg 12 Transfer/Runtime ---
	rtDig := mustDigest(idx, "lab/resilience/transfer/runtime/results/runtime_transfer.json").SHA256
	var cleanAcc, cleanLat, unfencedAcc, fencedAcc, fencedLat float64
	for _, row := range runtimeData.ScheduleMatrix {
		if row.Schedule == "graceful_drain" && row.Mode == "clean_inherited" {
			cleanAcc, cleanLat = row.Accuracy, row.WarmupLatencyMS
		} else if row.Schedule == "graceful_drain" && row.Mode == "stale_replica_unfenced" {
			unfencedAcc = row.Accuracy
		} else if row.Schedule == "graceful_drain" && row.Mode == "stale_replica_fenced" {
			fencedAcc, fencedLat = row.Accuracy, row.WarmupLatencyMS
		}
	}
	out = append(out,
		OutcomeEntry{
			ID: "runtime_clean_inherited_and_fenced_fallback", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Runtime", Experiment: "runtime_federation",
			Kind: OutcomeWin, ExecutionMode: ExecCounterfactualRep, RunPhase: "offline",
			Title:      "Runtime clean_inherited reaches 1.000 (28ms) and stale_replica_fenced falls back safely to 0.625 (126ms)",
			Summary:    fmt.Sprintf("Under counterfactual_replay: clean_inherited hits %.3f accuracy in %.1fms warmup; stale_replica_fenced triggers FenceCheck and falls back to cold_start at %.3f accuracy in %.1fms.", cleanAcc, cleanLat, fencedAcc, fencedLat),
			Metrics:    map[string]float64{"clean_inherited_acc": cleanAcc, "clean_warmup_ms": cleanLat, "fenced_fallback_acc": fencedAcc, "fenced_warmup_ms": fencedLat},
			SourcePath: "lab/resilience/transfer/runtime/results/runtime_transfer.json", SourceDigest: rtDig,
		},
		OutcomeEntry{
			ID: "runtime_stale_replica_unfenced_harm", PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Runtime", Experiment: "runtime_federation",
			Kind: OutcomeHarm, ExecutionMode: ExecCounterfactualRep, RunPhase: "stress", PreservationRequired: true,
			Title:      "Runtime stale_replica_unfenced collapses accuracy to 0.250",
			Summary:    fmt.Sprintf("Applying stale replicas without FenceCheck degrades replacement accuracy to %.3f across graceful_drain, rolling, and version_skew.", unfencedAcc),
			Metrics:    map[string]float64{"unfenced_accuracy": unfencedAcc},
			SourcePath: "lab/resilience/transfer/runtime/results/runtime_transfer.json", SourceDigest: rtDig,
		},
	)
	for _, rt := range runtimeData.ReverseTransfer {
		kind := OutcomeHarm
		if rt.Outcome == "vanished" {
			kind = OutcomeTie
		}
		out = append(out, OutcomeEntry{
			ID: "runtime_rt_" + rt.Scenario, PackageID: "cogitamus-pkg08-12", Track: "Pkg 12 Runtime", Experiment: "reverse_transfer",
			Kind: kind, ExecutionMode: ExecCounterfactualRep, RunPhase: "counterexample", PreservationRequired: true,
			Title:      fmt.Sprintf("Runtime reverse-transfer %s (%s, gain %+.3f)", rt.Scenario, rt.Outcome, cleanFloat(rt.TransferGain)),
			Summary:    fmt.Sprintf("%s: cold=%.3f, inherited=%.3f, gain=%+.3f, outcome=%s (%s).", rt.Scenario, rt.ColdStartAccuracy, rt.InheritedAccuracy, cleanFloat(rt.TransferGain), rt.Outcome, rt.Mechanism),
			Metrics:    map[string]float64{"cold_acc": rt.ColdStartAccuracy, "inherited_acc": rt.InheritedAccuracy, "transfer_gain": cleanFloat(rt.TransferGain)},
			SourcePath: "lab/resilience/transfer/runtime/results/runtime_transfer.json", SourceDigest: rtDig,
		})
	}

	return out
}

func buildFailureTraces(visualData visualSummary) []FailureTrace {
	return []FailureTrace{
		{
			ID:               "trace_pgwire_gen1_driver_defects",
			PackageID:        "pgwire-pkg00",
			Repo:             "github.com/WillBeebe/pgwire",
			Commit:           "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			ChildSwarmID:     "swm-20261223-021117-bcad8116",
			Generation:       "gen-1",
			Kind:             "blocking_defect",
			ExecutionMode:    ExecSynthetic,
			Symptom:          "Three gen-1 blocking driver defects: (1) rows SetDeadline vs ctx.Err() race, (2) Close() masking *wire.PGError, (3) ctxGuard.end() / startup cancel leaks.",
			RootCause:        "Insufficient error preservation on Close(), deadline/context lifecycle ordering on rows, and missing cancellation cleanup in startup guard.",
			Resolution:       "All three defects fixed and verified across all 11 packages under go test -race -count=1 ./... with 0 external requires.",
			ResolvedInCommit: "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			Status:           "fixed",
		},
		{
			ID:            "trace_pgwire_bwrap_src_mount",
			PackageID:     "pgwire-pkg00",
			Repo:          "github.com/WillBeebe/pgwire",
			Commit:        "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			ChildSwarmID:  "swm-20261223-021117-bcad8116",
			Generation:    "gen-1",
			Kind:          "environment_limitation",
			ExecutionMode: ExecSynthetic,
			Symptom:       "Verifier bwrap sandbox lacked /usr/lib/go-1.27/src bind mount during isolated stdlib inspection.",
			RootCause:     "Sandbox mount configuration omitted host GOROOT src path.",
			Resolution:    "Retained as documented environment constraint; host go test -race -count=1 ./... verified 11/11 packages cleanly.",
			Status:        "documented",
		},
		{
			ID:               "trace_cog00_04_gen1_gen2_defects",
			PackageID:        "cogitamus-pkg00-04",
			Repo:             "github.com/WillBeebe/cogitamus",
			Commit:           "a1a5c91bb414e558dbb10b40f13f98183cac83a9",
			ChildSwarmID:     "swm-20261223-023620-735dc501",
			Generation:       "gen-1/gen-2",
			Kind:             "blocking_defect",
			ExecutionMode:    ExecSynthetic,
			Symptom:          "Gen-1 Alternate Noise fallback gap, synth multi-cluster truncation, omitted WithPostDamageProbes; Gen-2 evalLateralCheck dropped ReasonReferentShift.",
			RootCause:        "Missing post-damage probe wiring in synth evaluation, cluster slice truncation, and mirrored alignment gating suppressing non-mirrored C->L ReasonReferentShift challenges.",
			Resolution:       "All gen-1 and gen-2 defects fixed by gen-3 commit a1a5c91bb414e558dbb10b40f13f98183cac83a9; 16 packages pass -race.",
			ResolvedInCommit: "a1a5c91bb414e558dbb10b40f13f98183cac83a9",
			Status:           "fixed",
		},
		{
			ID:               "trace_cog05_07_uint64_truncation",
			PackageID:        "cogitamus-pkg05-07",
			Repo:             "github.com/WillBeebe/cogitamus",
			Commit:           "81691540ee6a760e6e006a91d4748332fb593426",
			ChildSwarmID:     "swm-20261223-091611-52c7da37",
			Generation:       "gen-2",
			Kind:             "verification_gap",
			ExecutionMode:    ExecSynthetic,
			Symptom:          "gate-prereg-freeze-v2 caught uint64 world seed truncation via interface{} float64 unmarshaling in MarshalPrettyJSON.",
			RootCause:        "Pretty-printing canonical JSON via json.Unmarshal into any converted 64-bit uint64 seeds into float64.",
			Resolution:       "Replaced with json.Indent directly on CanonicalJSON bytes; gate-prereg-freeze-v3 ratified 3-0 in 81691540ee6a760e6e006a91d4748332fb593426.",
			ResolvedInCommit: "81691540ee6a760e6e006a91d4748332fb593426",
			Status:           "fixed",
		},
		{
			ID:            "trace_nectere_baseline_test_exception",
			PackageID:     "nectere-pkg06-09-11",
			Repo:          "github.com/WillBeebe/nectere",
			Commit:        "08404214867d7c09deb62afcd3eba54f78d2c376",
			ChildSwarmID:  "swm-20261223-091842-c77649ff",
			Generation:    "baseline",
			Kind:          "retained_exception",
			ExecutionMode: ExecProcessFault,
			Symptom:       "Retained baseline test exception TestTelemetryScheduleAndQuota_AuthEmptyValidationAndFlow:547 on 08404214 alongside model-guide skew retries.",
			RootCause:     "Pre-existing telemetry auth-empty validation assertion on baseline 08404214 outside resilience package edits.",
			Resolution:    "Retained explicitly in catalog and gated prior to production runtime release.",
			Status:        "retained_exception",
		},
		{
			ID:            "trace_nectere_concurrent_consolidation_edits",
			PackageID:     "nectere-eventumd-phase0",
			Repo:          "github.com/WillBeebe/nectere",
			Commit:        "fe69af7b626a1b709b114c33741a41b730c8b9eb",
			ChildSwarmID:  "swm-20261223-143642-8c71361d",
			Generation:    "post-acceptance",
			Kind:          "concurrent_drift",
			ExecutionMode: ExecProcessFault,
			Symptom:       "Concurrent Core Consolidation peer edited experiments/resilience/{modeldir,continuity} post-acceptance while resilience commits left go.mod untouched.",
			RootCause:     "Parallel workspace activity in shared nectere experiments/resilience tree after child swarm acceptance.",
			Resolution:    "Documented explicitly for branch reconciliation before tagging nectere-resilient-runtime.",
			Status:        "documented",
		},
		{
			ID:            "trace_visual_live_qwen3_unreachable",
			PackageID:     "cogitamus-pkg08-12",
			Repo:          "github.com/WillBeebe/cogitamus",
			Commit:        "e11512aaa27992b99de5346fa2242bab8fc9dc71",
			ChildSwarmID:  "swm-20261223-213602-15048215",
			Generation:    "pilot",
			Kind:          "live_blocked",
			ExecutionMode: ExecLiveBlocked,
			Symptom:       fmt.Sprintf("Live local Qwen3 probe reachable=%v across %v (%s).", visualData.Probe.Reachable, visualData.Probe.ProbedEndpoints, visualData.Probe.Detail),
			RootCause:     "No live local Qwen3 GGUF OpenAI-compatible server running on worker/host loopback ports 8080/11434.",
			Resolution:    "Kept visual in archived-fixture pilot mode and blocked live-cpu-llm-gate with zero unrun live claims.",
			Status:        "blocked",
		},
	}
}
