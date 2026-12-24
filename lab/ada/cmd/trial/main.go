package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const defaultManifestPath = "lab/ada/testdata/manifest.json"

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

// runCLI dispatches Ada 07 trial runner subcommands. Keeping dispatch in a pure
// function makes it simple to test and extend with a future `study` subcommand.
func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	cmd := strings.TrimSpace(args[0])
	rest := args[1:]

	switch cmd {
	case "offline":
		return cmdOffline(rest, stdout, stderr)
	case "pilot":
		return cmdPilot(rest, stdout, stderr)
	case "confirm":
		return cmdConfirm(rest, stdout, stderr)
	case "report":
		return cmdReport(rest, stdout, stderr)
	case "f1":
		return cmdF1(rest, stdout, stderr)
	case "f2":
		return cmdF2(rest, stdout, stderr)
	case "study":
		return cmdStudy(rest, stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "trial: unknown subcommand %q\n\n", cmd)
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Ada 07 Trial Runner")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  trial offline --manifest lab/ada/testdata/manifest.json [--seed 7107] [--out results/07-offline/run-001]")
	fmt.Fprintln(w, "  trial pilot   --arms S0,R300,R400,P300,P400 --seed 7107 [--manifest ...] [--paced=false] [--audio-dir ...] [--out ...]")
	fmt.Fprintln(w, "  trial confirm --control S0 --candidate P300 --seed 7108 [--manifest ...] [--paced=false] [--audio-dir ...] [--out ...]")
	fmt.Fprintln(w, "  trial report  --input results/07/run-001")
	fmt.Fprintln(w, "  trial f1      --seed 7107 [--out lab/ada/results/F1/run-001]")
	fmt.Fprintln(w, "  trial f2      --seed 7107 [--out lab/ada/results/F2/run-001]")
	fmt.Fprintln(w, "  trial study   --id ALL|A1,B1,... [--seed 7107] [--rev 430425f] [--out lab/ada/results] [--run-id run-001]")
}

func cmdOffline(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("offline", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	seed := fs.Int64("seed", 7107, "deterministic seed")
	outDir := fs.String("out", "", "optional output artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	res, err := replay.RunOffline(*manifestPath, *seed)
	if err != nil {
		fmt.Fprintf(stderr, "offline failed: %v\n", err)
		return 1
	}
	if strings.TrimSpace(*outDir) != "" {
		art := replay.ConvertOfflineToArtifact(res)
		if wErr := replay.WriteArtifactDir(*outDir, art); wErr != nil {
			fmt.Fprintf(stderr, "offline write artifact failed: %v\n", wErr)
			return 1
		}
	}

	fmt.Fprintf(stdout, "Ada 07 Offline Simulation (%s)\n", res.RunID)
	fmt.Fprintf(stdout, "  Passed:            %t (%d/%d checks)\n", res.Passed, res.PassedChecks, res.TotalChecks)
	fmt.Fprintf(stdout, "  Pause sweep cases: %d\n", res.PauseSweepCases)
	fmt.Fprintf(stdout, "  S0 parity:         %t\n", res.S0ParityVerified)
	fmt.Fprintf(stdout, "  WAV byte parity:   %t\n", res.ByteParityVerified)
	fmt.Fprintf(stdout, "  Cello->Piano 420:  %t\n", res.CelloPianoProofPassed)
	fmt.Fprintf(stdout, "  P5 double-pause:   %t\n", res.DoublePauseVerified)
	fmt.Fprintf(stdout, "  Zero leaked jobs:  %t\n", res.ZeroLeakedJobs)
	for _, c := range res.Checks {
		status := "PASS"
		if !c.Passed {
			status = "FAIL"
		}
		fmt.Fprintf(stdout, "  [%s] %s: %s\n", status, c.Name, c.Detail)
	}
	if !res.Passed {
		return 1
	}
	return 0
}

func cmdPilot(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pilot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	armsFlag := fs.String("arms", "S0,R300,R400,P300,P400", "comma-separated arms")
	seed := fs.Int64("seed", 7107, "deterministic seed")
	paced := fs.Bool("paced", false, "enable real-time 20 ms paced schedule")
	audioDir := fs.String("audio-dir", "", "optional directory of external consented 16 kHz mono WAVs")
	outDir := fs.String("out", "", "optional output artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	arms, err := parseArmsCSV(*armsFlag)
	if err != nil {
		fmt.Fprintf(stderr, "pilot: %v\n", err)
		return 2
	}

	art, sel, err := replay.RunPilotWithOptions(replay.PilotOptions{
		ManifestPath: *manifestPath,
		Arms:         arms,
		Seed:         *seed,
		Paced:        *paced,
		OutDir:       *outDir,
		AudioDir:     *audioDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "pilot failed: %v\n", err)
		return 1
	}

	printArtifactSummary(stdout, art)
	fmt.Fprintf(stdout, "  Candidate selected: %t (%s)\n", sel.Selected, sel.ChosenArm)
	fmt.Fprintf(stdout, "  Selection reason:   %s\n", sel.Reason)
	return 0
}

func cmdConfirm(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("confirm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	controlFlag := fs.String("control", "S0", "control arm")
	candidateFlag := fs.String("candidate", "", "locked candidate arm (R300, R400, P300, P400)")
	seed := fs.Int64("seed", 7108, "deterministic seed")
	paced := fs.Bool("paced", false, "enable real-time 20 ms paced schedule")
	audioDir := fs.String("audio-dir", "", "optional directory of external consented 16 kHz mono WAVs")
	outDir := fs.String("out", "", "optional output artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if strings.TrimSpace(*candidateFlag) == "" {
		fmt.Fprintln(stderr, "confirm: --candidate is required (select a passing arm from pilot first)")
		return 2
	}

	art, gate, err := replay.RunConfirmWithOptions(replay.ConfirmOptions{
		ManifestPath: *manifestPath,
		Control:      capture.Arm(strings.ToUpper(strings.TrimSpace(*controlFlag))),
		Candidate:    capture.Arm(strings.ToUpper(strings.TrimSpace(*candidateFlag))),
		Seed:         *seed,
		Paced:        *paced,
		OutDir:       *outDir,
		AudioDir:     *audioDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "confirm failed: %v\n", err)
		return 1
	}

	printArtifactSummary(stdout, art)
	fmt.Fprintf(stdout, "  Software gate:      passed=%t (%s) safety=%t reliability=%t speed=%t tail=%t workload=%t\n",
		gate.Passed, gate.Decision, gate.SafetyPassed, gate.ReliabilityPassed, gate.SpeedPassed, gate.TailPassed, gate.WorkloadPassed)
	if gate.StopAndRollbackRequired {
		fmt.Fprintln(stdout, "  ACTION REQUIRED:    STOP AND ROLLBACK (safety invariant violated)")
		return 1
	}
	return 0
}

func cmdReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputDir := fs.String("input", "", "path to completed redacted artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*inputDir) == "" {
		fmt.Fprintln(stderr, "report: --input is required")
		return 2
	}

	art, err := replay.ReadArtifactDir(*inputDir)
	if err != nil {
		fmt.Fprintf(stderr, "report validation failed: %v\n", err)
		return 1
	}
	if err := replay.ValidateRedactedText("report.md", art.ReportMarkdown); err != nil {
		fmt.Fprintf(stderr, "report text redaction failed: %v\n", err)
		return 1
	}

	printArtifactSummary(stdout, art)
	return 0
}

func cmdF1(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("f1", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seed := fs.Int64("seed", 7107, "deterministic seed")
	outDir := fs.String("out", "", "optional output artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	res, err := f1.RunStudy(*seed)
	if err != nil {
		fmt.Fprintf(stderr, "f1 study failed: %v\n", err)
		return 1
	}
	art := replay.ConvertF1StudyToArtifact(res, "", *seed)
	if strings.TrimSpace(*outDir) != "" {
		if wErr := replay.WriteArtifactDir(*outDir, art); wErr != nil {
			fmt.Fprintf(stderr, "f1 write artifact failed: %v\n", wErr)
			return 1
		}
	}
	printArtifactSummary(stdout, art)
	if res.OfflineDecision != "advance" {
		return 1
	}
	return 0
}

func cmdF2(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("f2", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seed := fs.Int64("seed", 7107, "deterministic seed")
	outDir := fs.String("out", "", "optional output artifact directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	res, err := f2.RunStudy(*seed)
	if err != nil {
		fmt.Fprintf(stderr, "f2 study failed: %v\n", err)
		return 1
	}
	art := replay.ConvertF2StudyToArtifact(res, "", *seed)
	if strings.TrimSpace(*outDir) != "" {
		if wErr := replay.WriteArtifactDir(*outDir, art); wErr != nil {
			fmt.Fprintf(stderr, "f2 write artifact failed: %v\n", wErr)
			return 1
		}
	}
	printArtifactSummary(stdout, art)
	if !res.Gate.OfflineGatePassed {
		return 1
	}
	return 0
}

func parseArmsCSV(csv string) ([]capture.Arm, error) {
	parts := strings.Split(csv, ",")
	var out []capture.Arm
	seen := make(map[capture.Arm]bool)
	for _, p := range parts {
		a := capture.Arm(strings.ToUpper(strings.TrimSpace(p)))
		if a == "" {
			continue
		}
		if !capture.ValidArm(a) {
			return nil, fmt.Errorf("unknown arm %q", a)
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no arms specified")
	}
	return out, nil
}

func printArtifactSummary(w io.Writer, art replay.ExperimentArtifact) {
	fmt.Fprintf(w, "Experiment %s (%s)\n", art.Summary.ExperimentID, art.Summary.RunID)
	fmt.Fprintf(w, "  Decision:         %s\n", art.Summary.Decision)
	if art.Summary.ChosenArm != "" {
		fmt.Fprintf(w, "  Chosen arm:       %s\n", art.Summary.ChosenArm)
	}
	if art.Summary.ChosenReason != "" {
		fmt.Fprintf(w, "  Reason:           %s\n", art.Summary.ChosenReason)
	}
	fmt.Fprintf(w, "  Provenance:       %s | backend=%s | clock=%s | rows=%d\n",
		art.Manifest.InputProvenance, art.Manifest.BackendMode, art.Manifest.ClockMode, len(art.Rows))

	if len(art.Summary.Arms) > 0 {
		fmt.Fprintln(w, "  Arm Summary:")
		fmt.Fprintf(w, "    %-20s %5s %5s %5s %8s %8s %8s %8s %7s\n",
			"ARM", "ATT", "VAL", "FAIL", "P50(ms)", "P95*(ms)", "BUSY(ms)", "VS_S0", "HIT%")
		keys := make([]string, 0, len(art.Summary.Arms))
		for k := range art.Summary.Arms {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			a := art.Summary.Arms[k]
			fmt.Fprintf(w, "    %-20s %5d %5d %5d %8.1f %8.1f %8.1f %7.2fx %6.1f%%\n",
				a.Arm, a.AttemptedCount, a.ValidCount, a.FailureCount,
				a.P50MS, a.ExploratoryP95MS, a.MedianCombinedBusyMS,
				a.CombinedBusyRatioVsS0, a.PreviewHitRate*100)
		}
	}

	if b := art.Summary.Bootstrap; b != nil {
		fmt.Fprintf(w, "  Paired gain:      median %.1f ms, 95%% CI [%.1f, %.1f] ms (%d pairs, %d clusters, %d draws)\n",
			b.MedianGainMS, b.Low95, b.High95, b.PairCount, b.ClusterCount, b.Draws)
		fmt.Fprintf(w, "  Valid-only sens:  median %.1f ms, 95%% CI [%.1f, %.1f] ms (%d pairs)\n",
			b.ValidPairsOnly.MedianGainMS, b.ValidPairsOnly.Low95, b.ValidPairsOnly.High95, b.ValidPairsOnly.PairCount)
	}

	if len(art.Summary.PendingChecks) > 0 {
		fmt.Fprintf(w, "  Pending checks (%d):\n", len(art.Summary.PendingChecks))
		for _, p := range art.Summary.PendingChecks {
			fmt.Fprintf(w, "    - %s\n", p)
		}
	}
}
