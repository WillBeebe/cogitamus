package main

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a4"
	"github.com/WillBeebe/cogitamus/lab/ada/memory"
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c4"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b4"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	adart "github.com/WillBeebe/cogitamus/lab/ada/runtime"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime/e3"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime/e4"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d4"
)

var allStudyOrder = []string{
	"F1", "F2", "07-offline", "07-pilot", "07",
	"A1", "A2", "A3", "A4",
	"B1", "B2", "B3", "B4",
	"C1", "C2", "C3", "C4",
	"D1", "D2", "D3", "D4",
	"E1", "E2", "E3", "E4",
}

func cmdStudy(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("study", flag.ContinueOnError)
	fs.SetOutput(stderr)
	idFlag := fs.String("id", "ALL", "study ID(s) comma-separated, or ALL")
	manifestPath := fs.String("manifest", defaultManifestPath, "path to Ada 07 manifest.json")
	seed := fs.Int64("seed", 7107, "deterministic base seed")
	codeRev := fs.String("rev", "430425f", "code revision tag for manifests")
	outRoot := fs.String("out", "", "optional results root (writes <out>/<ID>/<run-id>/)")
	runID := fs.String("run-id", "run-001", "run directory leaf name under <out>/<ID>/")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ids, err := resolveStudyIDs(*idFlag)
	if err != nil {
		fmt.Fprintf(stderr, "study: %v\n", err)
		return 2
	}

	var lockedArm capture.Arm = capture.ArmP300
	for _, id := range ids {
		art, chosen, err := runSingleStudy(id, *manifestPath, *seed, *codeRev, lockedArm)
		if err != nil {
			fmt.Fprintf(stderr, "study %s failed: %v\n", id, err)
			return 1
		}
		if id == "07-pilot" && chosen != "" && capture.ValidArm(chosen) {
			lockedArm = chosen
		}
		if strings.TrimSpace(*outRoot) != "" {
			dir := filepath.Join(*outRoot, id, *runID)
			if wErr := replay.WriteArtifactDir(dir, art); wErr != nil {
				fmt.Fprintf(stderr, "study %s write artifact failed: %v\n", id, wErr)
				return 1
			}
			if _, rErr := replay.ReadArtifactDir(dir); rErr != nil {
				fmt.Fprintf(stderr, "study %s artifact verification failed: %v\n", id, rErr)
				return 1
			}
		}
		fmt.Fprintf(stdout, "[%-10s] decision=%-12s rows=%-4d pending=%d\n",
			id, art.Summary.Decision, len(art.Rows), len(art.Summary.PendingChecks))
	}
	return 0
}

func resolveStudyIDs(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "ALL") {
		out := make([]string, len(allStudyOrder))
		copy(out, allStudyOrder)
		return out, nil
	}
	valid := make(map[string]string, len(allStudyOrder))
	for _, id := range allStudyOrder {
		valid[strings.ToUpper(id)] = id
	}
	parts := strings.Split(trimmed, ",")
	var out []string
	seen := make(map[string]bool)
	for _, p := range parts {
		k := strings.ToUpper(strings.TrimSpace(p))
		if k == "" {
			continue
		}
		canon, ok := valid[k]
		if !ok {
			return nil, fmt.Errorf("unknown study ID %q", p)
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no study IDs specified")
	}
	return out, nil
}

func runSingleStudy(id, manifestPath string, seed int64, codeRev string, lockedArm capture.Arm) (replay.ExperimentArtifact, capture.Arm, error) {
	switch id {
	case "F1":
		res, err := f1.RunStudy(seed)
		if err != nil {
			return replay.ExperimentArtifact{}, "", err
		}
		return replay.ConvertF1StudyToArtifact(res, codeRev, seed), "", nil
	case "F2":
		res, err := f2.RunStudy(seed)
		if err != nil {
			return replay.ExperimentArtifact{}, "", err
		}
		return replay.ConvertF2StudyToArtifact(res, codeRev, seed), "", nil
	case "07-offline":
		res, err := replay.RunOffline(manifestPath, seed)
		if err != nil {
			return replay.ExperimentArtifact{}, "", err
		}
		art := replay.ConvertOfflineToArtifact(res)
		art.Manifest.CodeRevision = codeRev
		return art, "", nil
	case "07-pilot":
		art, sel, err := replay.RunPilotWithOptions(replay.PilotOptions{
			ManifestPath: manifestPath,
			Arms:         capture.AllArms,
			Seed:         seed,
			CodeRevision: codeRev,
		})
		if err != nil {
			return replay.ExperimentArtifact{}, "", err
		}
		return art, capture.Arm(sel.ChosenArm), nil
	case "07":
		art, _, err := replay.RunConfirmWithOptions(replay.ConfirmOptions{
			ManifestPath: manifestPath,
			Control:      capture.ArmS0,
			Candidate:    lockedArm,
			Seed:         seed + 1,
			CodeRevision: codeRev,
		})
		if err != nil {
			return replay.ExperimentArtifact{}, "", err
		}
		return art, lockedArm, nil
	case "A1":
		_, art, err := listen.RunA1(seed, codeRev)
		return art, "", err
	case "A2":
		_, art, err := listen.RunA2(seed, codeRev)
		return art, "", err
	case "A3":
		_, art, err := a3.RunA3(seed, codeRev)
		return art, "", err
	case "A4":
		_, art, err := a4.RunA4(seed, codeRev)
		return art, "", err
	case "B1":
		_, art, err := plan.RunB1(seed, codeRev)
		return art, "", err
	case "B2":
		_, art, err := plan.RunB2(seed, codeRev)
		return art, "", err
	case "B3":
		_, art, err := b3.RunB3(seed, codeRev)
		return art, "", err
	case "B4":
		_, art, err := b4.RunB4(seed, codeRev)
		return art, "", err
	case "C1":
		_, art, err := memory.RunC1(seed, codeRev)
		return art, "", err
	case "C2":
		_, art, err := memory.RunC2(seed, codeRev)
		return art, "", err
	case "C3":
		_, art, err := c3.RunC3(seed, codeRev)
		return art, "", err
	case "C4":
		_, art, err := c4.RunC4(seed, codeRev)
		return art, "", err
	case "D1":
		_, art, err := voice.RunD1(seed, codeRev)
		return art, "", err
	case "D2":
		_, art, err := voice.RunD2(seed, codeRev)
		return art, "", err
	case "D3":
		_, art, err := d3.RunD3(seed, codeRev)
		return art, "", err
	case "D4":
		_, art, err := d4.RunD4(seed, codeRev)
		return art, "", err
	case "E1":
		_, art, err := adart.RunE1(seed, codeRev)
		return art, "", err
	case "E2":
		_, art, err := adart.RunE2(seed, codeRev)
		return art, "", err
	case "E3":
		_, art, err := e3.RunE3(seed, codeRev)
		return art, "", err
	case "E4":
		_, art, err := e4.RunE4(seed, codeRev)
		return art, "", err
	default:
		return replay.ExperimentArtifact{}, "", fmt.Errorf("unhandled study ID %q", id)
	}
}
