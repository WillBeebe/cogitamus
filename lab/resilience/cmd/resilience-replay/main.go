package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
)

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		if err == flag.ErrHelp {
			return ExitOK
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitCodeForError(err)
	}

	res, err := Run(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitCodeForError(err)
	}

	if cfg.JSONOutput || cfg.OutPath == "-" {
		if _, err := stdout.Write(res.JSONBytes); err != nil {
			fmt.Fprintf(stderr, "error writing JSON output: %v\n", err)
			return ExitError
		}
		return ExitOK
	}

	printSummary(stdout, res)
	return ExitOK
}

func parseFlags(args []string, stderr io.Writer) (Config, error) {
	var cfg Config
	fs := flag.NewFlagSet("resilience-replay", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fs.StringVar(&cfg.Mode, "mode", "all", "replay mode: all|golden|synth|historical|verify")
	fs.StringVar(&cfg.OutPath, "out", "", "optional file path to write deterministic JSON report (or '-' for stdout)")
	fs.StringVar(&cfg.GoldenPath, "golden", "", "path to golden JSON artifact (defaults to testdata/golden_report.json or golden_moving_cup.json)")
	fs.BoolVar(&cfg.VerifyGolden, "verify-golden", false, "verify produced deterministic report against golden JSON artifact and SHA-256 commitment")
	fs.BoolVar(&cfg.WriteGolden, "write-golden", false, "write deterministic golden JSON artifact and update SHA256SUMS")
	fs.BoolVar(&cfg.JSONOutput, "json", false, "emit full deterministic JSON report on stdout")
	fs.IntVar(&cfg.BootstrapResamples, "bootstrap-resamples", stats.DefaultBootstrapResamples, "cluster bootstrap resample count (>= 10000)")
	fs.IntVar(&cfg.SynthWorlds, "synth-worlds", DefaultSynthWorlds, "number of deterministic synthetic worlds to evaluate (1..32)")
	fs.StringVar(&cfg.FixturePath, "fixture", "", "optional override path to moving_cup_golden.json")
	fs.StringVar(&cfg.HistoricalDir, "historical-dir", "", "optional override path to world/historical/testdata")
	fs.StringVar(&cfg.ResilienceRoot, "resilience-root", "", "optional override path to lab/resilience")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return Config{}, flag.ErrHelp
		}
		return Config{}, fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("%w: unexpected positional arguments %v", errUsage, fs.Args())
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "golden":
			cfg.GoldenExplicit = true
		case "verify-golden":
			cfg.VerifyGoldenSet = true
		case "bootstrap-resamples":
			cfg.BootstrapResamplesSet = true
			if cfg.BootstrapResamples != stats.DefaultBootstrapResamples {
				cfg.CustomInputsSet = true
			}
		case "synth-worlds":
			cfg.SynthWorldsSet = true
			if cfg.SynthWorlds != DefaultSynthWorlds {
				cfg.CustomInputsSet = true
			}
		case "fixture", "historical-dir":
			cfg.CustomInputsSet = true
		}
	})

	return cfg, nil
}

func printSummary(w io.Writer, res RunResult) {
	rep := res.Report
	fmt.Fprintf(w, "resilience-replay mode=%s contract=%s manifest=%s\n",
		rep.Mode, rep.ContractVersion, rep.ManifestDigest[:16])

	if g := rep.Golden; g != nil {
		fmt.Fprintf(w, "golden: fixture=%d/%d conditions=%d logical -> %d distinct (all_in_113=%v) equiv_pairs=%d unique_receipts=%v\n",
			g.FixtureUsefulCount, g.FixtureTotalCount,
			g.LogicalConditions, g.DistinctExecutions, g.AllIn113,
			len(g.EquivalencePairs), g.UniqueReceiptCheck)
		if g.Routing != nil {
			fmt.Fprintf(w, "  routing: private_dnlc=%.1f%% overlap_dnlc=%.1f%% overlap_gain=%+.1f pts\n",
				g.Routing.Private.Scores[0b1111], g.Routing.Overlap.Scores[0b1111], g.Routing.OverlapGain)
		}
		fmt.Fprintf(w, "  fork: turn=%d private=%s overlap=%s earliest=%s(%s/%s) digests_diverge=%v\n",
			g.Fork.ForkTurn, g.Fork.PrivateFieldValue, g.Fork.OverlapFieldValue,
			g.Fork.EarliestDecisiveID, g.Fork.EarliestDecisiveCheck, g.Fork.EarliestDecisiveReason,
			g.Fork.DigestsDiverge)
		fmt.Fprintf(w, "  counterfactual: withheld=%s affected_turns=%d turn2_horiz=%s res_flipped=%v ans_flipped=%v mem_diff=%v score_delta=%d\n",
			g.Counterfactual.WithheldChallengeID, g.Counterfactual.AffectedTurns,
			g.Counterfactual.CounterfactualTurn2Horizontal,
			g.Counterfactual.ResolutionFlipped, g.Counterfactual.AnswerFlipped,
			g.Counterfactual.MemoryDigestDiff, g.Counterfactual.ScoreDelta)
		fmt.Fprintf(w, "  negative_controls: echo_rejected=%v (roots=%d horiz=%s) reversal_preserved=%v (flicker=%v horiz=%s)\n",
			g.NegativeControls.EchoRejected, g.NegativeControls.EchoDistinctRoots, g.NegativeControls.EchoResolvedValue,
			g.NegativeControls.ReversalPreserved, g.NegativeControls.ReversalFlickerSuppressed, g.NegativeControls.ReversalResolvedValue)
		fmt.Fprintf(w, "  offline_regrade: exact_grade=%v exact_stats=%v useful=%d calls=%d model_disabled=%v non_replay_rejected=%v tamper_rejected=%v\n",
			g.OfflineRegrade.ExactGradeMatch, g.OfflineRegrade.ExactStatsMatch,
			g.OfflineRegrade.UsefulCount, g.OfflineRegrade.ModelCallsAttempted,
			g.OfflineRegrade.ModelAccessDisabled, g.OfflineRegrade.NonReplayInvokerRejected,
			g.OfflineRegrade.TamperProbeRejected)
	}

	if s := rep.Synth; s != nil {
		fmt.Fprintf(w, "synth: split=%s worlds=%d matrix=%d/%d/%d scheduled=%d split_disjoint=%v twins_same_pub=%v perm_invariant=%v\n",
			s.Split, len(s.WorldIDs),
			s.ProtocolMatrix.TotalDesigns, s.ProtocolMatrix.LogicalConditions, s.ProtocolMatrix.DistinctEndpoints,
			s.ProtocolMatrix.ScheduledConditionsPerWorld,
			s.SplitDisjointnessOK, s.AmbiguousTwinsSamePub,
			s.PermutationInvariance.OriginalExecutionDigest == s.PermutationInvariance.PermutedExecutionDigest)
		fmt.Fprintf(w, "  panel: healthy=%d/%d (%.1f%%) damaged=%d/%d (%.1f%%) lost_service=%d bootstrap_resamples=%d overlap_gain=%+.2f\n",
			s.Panel.HealthyReport.UsefulCount, s.Panel.HealthyReport.AnswerableIntactCount, s.Panel.HealthyReport.UsefulRate,
			s.Panel.DamagedReport.UsefulCount, s.Panel.DamagedReport.AnswerableIntactCount, s.Panel.DamagedReport.UsefulRate,
			s.Panel.TwinComparison.LostService, s.Panel.Bootstrap.Resamples, s.Panel.Bootstrap.OverlapGain.Estimate)
	}

	if h := rep.Historical; h != nil {
		fmt.Fprintf(w, "historical: verified_files=%d manifest=%s studies=%d\n",
			h.VerifiedFiles, h.ManifestSHA256[:16], len(h.Studies))
		for _, st := range h.Studies {
			var qW, lW int
			for _, ws := range st.StudyResults.Writers {
				if ws.Model == "qwen" {
					qW = ws.All
				} else if ws.Model == "luna" {
					lW = ws.All
				}
			}
			var qR, lR int
			for _, rs := range st.StudyResults.Readers {
				if rs.Memory == "qwen" {
					qR = rs.Correct
				} else if rs.Memory == "luna" {
					lR = rs.Correct
				}
			}
			fmt.Fprintf(w, "  study=%s histories=%d parity=%v writers(qwen=%d/30,luna=%d/30) readers(qwen=%d/50,luna=%d/50) turn1=%s\n",
				st.StudyID, st.RoutedHistories, st.DirectVsReconstructed, qW, lW, qR, lR, st.RoutedExecutionDigest[:16])
		}
	}

	if a := rep.Audit; a != nil {
		fmt.Fprintf(w, "audit: ast_blinding_violations=%d sealed_check_dir=%d global_math_rand_files=%d\n",
			a.ASTViolations, a.SealedCheckDirCount, len(a.GlobalRandFiles))
	}

	fmt.Fprintf(w, "report_sha256=%s golden_verified=%v\n", res.ReportSHA256, res.GoldenVerified)
}
