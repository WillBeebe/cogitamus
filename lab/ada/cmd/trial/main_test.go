package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func manifestPathForTest(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "manifest.json")
}

func TestCLISubcommandsEndToEnd(t *testing.T) {
	manifest := manifestPathForTest(t)
	tmp := t.TempDir()

	offlineDir := filepath.Join(tmp, "07-offline")
	pilotDir := filepath.Join(tmp, "07-pilot")
	confirmDir := filepath.Join(tmp, "07-confirm")
	f1Dir := filepath.Join(tmp, "F1")
	f2Dir := filepath.Join(tmp, "F2")

	// 1. offline
	var out, errBuf bytes.Buffer
	code := runCLI([]string{"offline", "--manifest", manifest, "--seed", "7107", "--out", offlineDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("offline exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Passed:            true") {
		t.Errorf("unexpected offline output:\n%s", out.String())
	}

	// 2. pilot
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"pilot", "--manifest", manifest, "--arms", "S0,R300,R400,P300,P400", "--seed", "7107", "--paced=false", "--out", pilotDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("pilot exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Candidate selected: true (P300)") {
		t.Errorf("unexpected pilot output:\n%s", out.String())
	}

	// 3. confirm
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"confirm", "--manifest", manifest, "--control", "S0", "--candidate", "P300", "--seed", "7108", "--paced=false", "--out", confirmDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("confirm exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Software gate:      passed=true") {
		t.Errorf("unexpected confirm output:\n%s", out.String())
	}

	// 4. report
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"report", "--input", confirmDir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("report exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "Decision:         inconclusive") {
		t.Errorf("unexpected report output:\n%s", out.String())
	}

	// 5. f1
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"f1", "--seed", "7107", "--out", f1Dir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("f1 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}

	// 6. f2
	out.Reset()
	errBuf.Reset()
	code = runCLI([]string{"f2", "--seed", "7107", "--out", f2Dir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("f2 exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}

	// 7. Binary exec smoke test (builds and invokes trial report --input <confirmDir>).
	binPath := filepath.Join(tmp, "trial-bin")
	buildCmd := exec.Command("go", "build", "-mod=readonly", "-o", binPath, ".")
	if bOut, bErr := buildCmd.CombinedOutput(); bErr != nil {
		t.Fatalf("go build trial binary failed: %v\n%s", bErr, string(bOut))
	}
	execCmd := exec.Command(binPath, "report", "--input", confirmDir)
	eOut, eErr := execCmd.CombinedOutput()
	if eErr != nil {
		t.Fatalf("trial binary report failed: %v\n%s", eErr, string(eOut))
	}
	if !strings.Contains(string(eOut), "Experiment 07") {
		t.Errorf("unexpected binary output:\n%s", string(eOut))
	}
}

func TestCLIStudySubcommand(t *testing.T) {
	tmp := t.TempDir()
	var out, errBuf bytes.Buffer
	code := runCLI([]string{"study", "--id", "A1,C1,E4", "--seed", "7107", "--rev", "test-rev", "--out", tmp, "--run-id", "run-001"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("study exited %d: stderr=%s stdout=%s", code, errBuf.String(), out.String())
	}
	for _, want := range []string{"[A1", "[C1", "[E4"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in study output:\n%s", want, out.String())
		}
	}
}
