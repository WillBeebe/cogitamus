package manifest_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/manifest"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestUncertaintyBootstrapBonferroniAndRareFailures(t *testing.T) {
	selRows := makeCalibrationRows(spec.SplitSelection, 24, 6.5, 5.0, 1.0, 20, 0)
	frozen, err := manifest.FreezeCompetitorsFromSelectionSplit(selRows, manifest.SelectionConfig{})
	if err != nil {
		t.Fatalf("FreezeCompetitorsFromSelectionSplit: %v", err)
	}

	uncCfg := manifest.DefaultUncertaintyConfig()
	uncCfg.UseSimpleCompetitor = true
	uncCfg.UseServiceDeficit = true
	uncCfg.MaxRareFailureUpper = 0.30

	unc, err := manifest.EvaluateStudyUncertainty(selRows, uncCfg, &frozen)
	if err != nil {
		t.Fatalf("EvaluateStudyUncertainty: %v", err)
	}
	if unc.Bootstrap.Resamples != 10_000 || unc.Bootstrap.FamilySize != 5 || unc.Bootstrap.BonferroniAlpha != 0.01 {
		t.Fatalf("unexpected bootstrap parameters: %+v", unc.Bootstrap)
	}
	if !unc.RareFailures.AllZeroFailures || !unc.RareFailures.RuleOfThreeApplicable {
		t.Fatalf("expected AllZeroFailures & RuleOfThreeApplicable, got %+v", unc.RareFailures)
	}
	if !unc.Decision.Superadditive || !unc.Decision.ExchangeAddsValue || !unc.Decision.ResilienceImproved ||
		!unc.Decision.HealthyNonInferior || !unc.Decision.UnsupportedNonWorse || !unc.Decision.RareFailureGatePass ||
		!unc.Decision.WorthAdvancing {
		t.Fatalf("expected all preregistered decision rules to pass on positive calibrated rows, got %+v", unc.Decision)
	}

	// Exploratory unadjusted two-sided intervals must be present and strictly inside Bonferroni one-sided bounds.
	ovlExp, ok := unc.ExploratoryIntervals["overlap_gain"]
	if !ok {
		t.Fatal("missing exploratory interval for overlap_gain")
	}
	if unc.Bootstrap.OverlapGain.OneSidedLowerBonferroni > ovlExp.TwoSidedLower {
		t.Fatalf("Bonferroni lower (%v) > unadjusted two-sided lower (%v)",
			unc.Bootstrap.OverlapGain.OneSidedLowerBonferroni, ovlExp.TwoSidedLower)
	}

	// Reject < 10,000 resamples.
	badCfg := uncCfg
	badCfg.Resamples = 9999
	if _, err := manifest.EvaluateStudyUncertainty(selRows, badCfg, &frozen); !errors.Is(err, stats.ErrInvalidBootstrapConfig) {
		t.Fatalf("resamples=9999 error = %v, want stats.ErrInvalidBootstrapConfig", err)
	}

	// Verify rare non-zero failure bounds disable RuleOfThreeApplicable and trigger gate if above cap.
	rareRows := makeCalibrationRows(spec.SplitSelection, 24, 6.5, 5.0, 1.0, 20, 1)
	rareCfg := uncCfg
	rareCfg.MaxRareFailureUpper = 0.05
	rareUnc, err := manifest.EvaluateStudyUncertainty(rareRows, rareCfg, &frozen)
	if err != nil {
		t.Fatalf("EvaluateStudyUncertainty(rare failures): %v", err)
	}
	if rareUnc.RareFailures.AllZeroFailures || rareUnc.RareFailures.RuleOfThreeApplicable {
		t.Fatalf("expected RuleOfThreeApplicable=false with non-zero failures, got %+v", rareUnc.RareFailures)
	}
	if rareUnc.Decision.RareFailureGatePass || rareUnc.Decision.WorthAdvancing {
		t.Fatalf("expected rare failure gate failure when upper=%v > 0.05", rareUnc.RareFailures.ConservativeUpper)
	}
}

func TestConfirmationManifestFreezeVerifyAndTamperRejection(t *testing.T) {
	selRows := makeCalibrationRows(spec.SplitSelection, 24, 6.5, 5.0, 1.0, 20, 0)
	resilienceRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}

	m, err := manifest.FreezeConfirmationManifest(selRows, manifest.ManifestFreezeConfig{
		ManifestID:        "prereg-cnf-manifest-20261223",
		Version:           "v1",
		CreatedAtUTC:      "2026-12-23T09:00:00Z",
		AccordGateID:      manifest.AccordGatePreregFreeze,
		AccordApproved:    true,
		ReplicationCount:  24,
		ResilienceRootDir: resilienceRoot,
	})
	if err != nil {
		t.Fatalf("FreezeConfirmationManifest: %v", err)
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := m.VerifyDigest(); err != nil {
		t.Fatalf("VerifyDigest: %v", err)
	}
	if err := m.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("VerifyFrozenForConfirmation: %v", err)
	}

	canon, err := m.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	dig, err := m.Digest()
	if err != nil {
		t.Fatalf("Digest: %v", err)
	}
	if !spec.IsValidSHA256(dig) || dig != spec.SHA256Hex(canon) || dig != m.ManifestDigest {
		t.Fatalf("digest mismatch: dig=%s sha256(canon)=%s manifest_digest=%s", dig, spec.SHA256Hex(canon), m.ManifestDigest)
	}
	if len(canon) >= spec.MaxContractBytes {
		t.Fatalf("ConfirmationManifest canonical size %d exceeds MaxContractBytes %d", len(canon), spec.MaxContractBytes)
	}
	var strictCanon manifest.ConfirmationManifest
	if err := spec.DecodeCanonical(canon, &strictCanon); err != nil {
		t.Fatalf("spec.DecodeCanonical(ConfirmationManifest): %v", err)
	}

	signedBytes, err := m.MarshalSignedJSON()
	if err != nil {
		t.Fatalf("MarshalSignedJSON: %v", err)
	}
	reloaded, err := manifest.DecodeConfirmationManifest(signedBytes)
	if err != nil {
		t.Fatalf("DecodeConfirmationManifest: %v", err)
	}
	if err := reloaded.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("reloaded VerifyFrozenForConfirmation: %v", err)
	}
	prettyBytes, err := m.MarshalPrettyJSON()
	if err != nil {
		t.Fatalf("MarshalPrettyJSON: %v", err)
	}
	reloadedPretty, err := manifest.DecodeConfirmationManifest(prettyBytes)
	if err != nil {
		t.Fatalf("DecodeConfirmationManifest(MarshalPrettyJSON): %v", err)
	}
	if err := reloadedPretty.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("reloadedPretty VerifyFrozenForConfirmation: %v", err)
	}
	if reloadedPretty.Splits.Selection != m.Splits.Selection ||
		reloadedPretty.Splits.Confirmation != m.Splits.Confirmation ||
		reloadedPretty.Splits.Replication != m.Splits.Replication {
		t.Fatalf("MarshalPrettyJSON corrupted 64-bit split seeds: got %+v, want %+v", reloadedPretty.Splits, m.Splits)
	}
	t.Logf("sample ConfirmationManifest canonical_bytes=%d sha256=%s selected_n=%d paid_call_ceiling=%d",
		len(canon), dig, m.PowerPlan.SelectedN, m.PaidCallBudget.TotalCallCeiling)

	// Fail-closed tamper and missing-field checks.
	t.Run("missing_manifest_digest", func(t *testing.T) {
		tampered := m
		tampered.ManifestDigest = ""
		if err := tampered.VerifyDigest(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("tampered_selected_n_without_reseal", func(t *testing.T) {
		tampered := m
		tampered.PowerPlan.SelectedN = m.PowerPlan.SelectedN + 10
		if err := tampered.VerifyDigest(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("wrong_accord_gate_id", func(t *testing.T) {
		tampered := m
		tampered.AccordGateID = "gate-wrong"
		tampered, err := tampered.Seal()
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("unapproved_accord_gate", func(t *testing.T) {
		tampered := m
		tampered.AccordApproved = false
		tampered, err := tampered.Seal()
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("resamples_below_10000", func(t *testing.T) {
		tampered := m
		tampered.Bootstrap.Resamples = 9999
		if err := tampered.Validate(); !errors.Is(err, stats.ErrInvalidBootstrapConfig) {
			t.Fatalf("got %v, want stats.ErrInvalidBootstrapConfig", err)
		}
	})

	t.Run("overlapping_or_wrong_split_seed_range", func(t *testing.T) {
		selMeta, _ := synth.SplitNamespace(spec.SplitSelection)
		tampered := m
		tampered.Splits.Confirmation.MinSeed = selMeta.MinSeed
		tampered.Splits.Confirmation.MaxSeed = selMeta.MaxSeed
		if err := tampered.Validate(); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("got %v, want spec.ErrInvalidSplit", err)
		}
	})

	t.Run("tampered_sealed_audit_and_unopened_keys", func(t *testing.T) {
		tampered := m
		tampered.SealedAudit.ConfirmationKeysUnopened = false
		tampered, err := tampered.Seal()
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}

		tampered2 := m
		tampered2.SealedAudit.GlobalMathRandCount = 1
		sealedAudit, err := tampered2.SealedAudit.Seal()
		if err != nil {
			t.Fatal(err)
		}
		tampered2.SealedAudit = sealedAudit
		tampered2, err = tampered2.Seal()
		if err != nil {
			t.Fatal(err)
		}
		if err := tampered2.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("weakened_decision_margins", func(t *testing.T) {
		tampered := m
		tampered.DecisionMargins.MinSurplusOverlap = 1.0
		tampered.PowerPlan.Margins.MinSurplusOverlap = 1.0
		tampered, err := tampered.Seal()
		if err != nil {
			t.Fatal(err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("underpowered_selected_n", func(t *testing.T) {
		tampered := m
		tampered.PowerPlan.AchievedTargetPower = false
		tampered, err := tampered.Seal()
		if err != nil {
			t.Fatal(err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); !errors.Is(err, manifest.ErrManifestTampered) {
			t.Fatalf("got %v, want ErrManifestTampered", err)
		}
	})

	t.Run("nonzero_retries_rejected", func(t *testing.T) {
		tampered := m
		tampered.PaidCallBudget.MaxRetries = 1
		if err := tampered.Validate(); !errors.Is(err, spec.ErrBudgetExceeded) {
			t.Fatalf("got %v, want spec.ErrBudgetExceeded", err)
		}
	})

	t.Run("negative_paid_observer_bypass_rejected", func(t *testing.T) {
		tampered := m
		tampered.PaidCallBudget.PaidObserverCallsPerWorld = -620
		tampered.PaidCallBudget.PaidCallsPerWorld = 0
		tampered.PaidCallBudget.TotalCallCeiling = 0
		tampered.PaidCallBudget.MaxTotalInputTokens = 0
		tampered.PaidCallBudget.MaxTotalOutputTokens = 0
		tampered.PaidCallBudget.MaxTotalTokens = 0
		if err := tampered.PaidCallBudget.Validate(); err == nil {
			t.Fatal("expected negative PaidObserverCallsPerWorld bypass to fail PaidCallBudget.Validate()")
		}
		if err := tampered.Validate(); err == nil {
			t.Fatal("expected negative PaidObserverCallsPerWorld bypass to fail manifest.Validate()")
		}
		if _, err := tampered.Seal(); err == nil {
			t.Fatal("expected tampered PaidCallBudget to fail Seal()")
		}
		if err := tampered.VerifyFrozenForConfirmation(); err == nil {
			t.Fatal("expected tampered PaidCallBudget to fail VerifyFrozenForConfirmation()")
		}
	})

	t.Run("selected_n_not_in_candidates_rejected", func(t *testing.T) {
		tampered := m
		tampered.PowerPlan.SelectedN = 2
		tampered.Splits.Confirmation.WorldCount = 2
		tampered.PaidCallBudget, err = manifest.CalculatePkg08PaidCallBound(manifest.DefaultPaidCallBudgetConfig(2))
		if err != nil {
			t.Fatalf("CalculatePkg08PaidCallBound(2): %v", err)
		}
		if err := tampered.PowerPlan.Validate(); !errors.Is(err, manifest.ErrInvalidPowerConfig) {
			t.Fatalf("PowerPlan.Validate(SelectedN=2) = %v, want ErrInvalidPowerConfig", err)
		}
		if err := tampered.Validate(); !errors.Is(err, manifest.ErrInvalidPowerConfig) {
			t.Fatalf("manifest.Validate(SelectedN=2) = %v, want ErrInvalidPowerConfig", err)
		}
		if err := tampered.VerifyFrozenForConfirmation(); err == nil {
			t.Fatal("VerifyFrozenForConfirmation(SelectedN=2) unexpectedly succeeded")
		}
	})

	t.Run("selected_n_underpowered_candidate_rejected", func(t *testing.T) {
		tampered := m
		tampered.PowerPlan.SelectedN = tampered.PowerPlan.Candidates[0].SampleSizeN
		tampered.PowerPlan.Candidates[0].JointPower = 0.40
		tampered.PowerPlan.Candidates[0].MeetsTargetPower = false
		if err := tampered.PowerPlan.Validate(); !errors.Is(err, manifest.ErrInvalidPowerConfig) {
			t.Fatalf("PowerPlan.Validate(underpowered candidate) = %v, want ErrInvalidPowerConfig", err)
		}
	})
}

func TestFreezeConfirmationManifestIndividualFieldDefaulting(t *testing.T) {
	selRows := makeCalibrationRows(spec.SplitSelection, 24, 6.5, 5.0, 1.0, 20, 0)

	// 1. Zero Resamples must preserve custom UncertaintyConfig fields;
	//    zero CandidateSampleSizes/TrialsPerN must preserve custom PowerConfig fields;
	//    zero ExecutionsPerTrace must preserve custom BudgetConfig fields.
	m, err := manifest.FreezeConfirmationManifest(selRows, manifest.ManifestFreezeConfig{
		AccordApproved: true,
		UncertaintyConfig: manifest.UncertaintyConfig{
			Seed:                "custom-unc-seed-v1",
			UseSimpleCompetitor: true,
			UseServiceDeficit:   true,
			MaxRareFailureUpper: 0.30,
		},
		PowerConfig: manifest.PowerSimulationConfig{
			Seed:        "custom-pwr-seed-v1",
			TargetPower: 0.92,
		},
		BudgetConfig: manifest.PaidCallBudgetConfig{
			ObserversPaid:      true,
			CostPer1KTokensUSD: 0.002,
		},
	})
	if err != nil {
		t.Fatalf("FreezeConfirmationManifest(individual field defaulting): %v", err)
	}
	if err := m.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("VerifyFrozenForConfirmation: %v", err)
	}
	if m.Bootstrap.Resamples != stats.DefaultBootstrapResamples || m.Bootstrap.Seed != "custom-unc-seed-v1" {
		t.Fatalf("Bootstrap lost custom Seed or failed to default Resamples: %+v", m.Bootstrap)
	}
	if m.SelectionSummary == nil || !m.SelectionSummary.Decision.RareFailureGatePass || !m.SelectionSummary.Decision.WorthAdvancing {
		t.Fatalf("expected SelectionSummary decision to reflect custom options: %+v", m.SelectionSummary)
	}
	if m.PowerPlan.Seed != "custom-pwr-seed-v1" || m.PowerPlan.TargetPower != 0.92 {
		t.Fatalf("PowerPlan lost custom Seed or TargetPower: seed=%q target=%.2f", m.PowerPlan.Seed, m.PowerPlan.TargetPower)
	}
	if !m.PaidCallBudget.ObserversPaid || m.PaidCallBudget.PaidObserverCallsPerWorld == 0 ||
		m.PaidCallBudget.BaselineCallsPerWorld != 80 || m.PaidCallBudget.EstimatedMaxUSD <= 0 {
		t.Fatalf("PaidCallBudget dropped custom ObserversPaid/USD or baseline defaults: %+v", m.PaidCallBudget)
	}

	// 2. Non-zero Resamples >= 10,000 with empty Seed must default Bootstrap.Seed and pass Validate().
	m2, err := manifest.FreezeConfirmationManifest(selRows, manifest.ManifestFreezeConfig{
		AccordApproved: true,
		UncertaintyConfig: manifest.UncertaintyConfig{
			Resamples: 10_000,
		},
	})
	if err != nil {
		t.Fatalf("FreezeConfirmationManifest(resamples=10000, empty Seed): %v", err)
	}
	if m2.Bootstrap.Seed != manifest.DefaultBootstrapSeed {
		t.Fatalf("Bootstrap.Seed = %q, want %q", m2.Bootstrap.Seed, manifest.DefaultBootstrapSeed)
	}
	if err := m2.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("VerifyFrozenForConfirmation(m2): %v", err)
	}
}

func TestPackageManifestNoGlobalMathRandAndNoPython(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".py") {
			t.Fatalf("forbidden Python file %q in study/manifest", name)
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", name, err)
			}
			if p == "math/rand" {
				t.Fatalf("%s imports forbidden global math/rand", name)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != "rand" {
				return true
			}
			if sel.Sel.Name != "New" && sel.Sel.Name != "NewChaCha8" && sel.Sel.Name != "Rand" {
				t.Fatalf("%s references disallowed package-level math/rand/v2 symbol rand.%s", name, sel.Sel.Name)
			}
			return true
		})
	}

	violations, err := sealed.CheckDir(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("import blinding violations: %v", violations)
	}
}
