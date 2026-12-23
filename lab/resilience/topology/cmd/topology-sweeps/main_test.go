package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTopologySweepsSmokeAll(t *testing.T) {
	tmp := t.TempDir()
	if err := run(topoConfig{OutDir: tmp, Mode: "all"}); err != nil {
		t.Fatalf("run(all): %v", err)
	}
	required := []string{
		filepath.Join("slot6", "slot6_catalog.json"),
		filepath.Join("slot6", "subsets.csv"),
		filepath.Join("slot6", "loss_summary.csv"),
		filepath.Join("slot6", "report.md"),
		filepath.Join("slot6", "SHA256SUMS"),
		filepath.Join("trefoil18", "trefoil18.json"),
		filepath.Join("trefoil18", "trefoil18_catalog.csv"),
		filepath.Join("trefoil18", "topology_comparison.csv"),
		filepath.Join("trefoil18", "report.md"),
		filepath.Join("trefoil18", "SHA256SUMS"),
		filepath.Join("capacity", "capacity.json"),
		filepath.Join("capacity", "experiment_a.csv"),
		filepath.Join("capacity", "experiment_b.csv"),
		filepath.Join("capacity", "minimal_cuts.csv"),
		filepath.Join("capacity", "counterexample_1.csv"),
		filepath.Join("capacity", "counterexample_2.csv"),
		filepath.Join("capacity", "report.md"),
		filepath.Join("capacity", "SHA256SUMS"),
	}
	for _, rel := range required {
		info, err := os.Stat(filepath.Join(tmp, rel))
		if err != nil {
			t.Fatalf("missing output %s: %v", rel, err)
		}
		if info.Size() == 0 {
			t.Fatalf("empty output %s", rel)
		}
	}
}
