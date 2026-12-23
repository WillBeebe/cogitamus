package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/manifest"
)

func TestResilienceSweepsSmokeAllModes(t *testing.T) {
	tmp := t.TempDir()
	cfg := sweepConfig{
		OutDir:                 tmp,
		MatrixWorlds:           1,
		ScreenSelWorlds:        1,
		ScreenRepWorlds:        1,
		BaselineWorlds:         1,
		ManifestWorlds:         12,
		ManifestBalancedBlocks: true,
		CreatedAtUTC:           "2026-12-23T09:00:00Z",
		ManifestID:             "smoke-manifest",
		Version:                "v1",
		AccordGateID:           manifest.AccordGatePreregFreeze,
		AccordQuorumDigest:     spec.SHA256Hex([]byte("smoke-accord-quorum")),
	}
	for _, mode := range []string{"matrix21", "screen113", "baselines", "seal-manifest"} {
		c := cfg
		c.Mode = mode
		if err := run(c); err != nil {
			t.Fatalf("run(%s): %v", mode, err)
		}
	}

	required := []string{
		filepath.Join("matrix21", "matrix21.json"),
		filepath.Join("matrix21", "SHA256SUMS"),
		filepath.Join("screen113", "screen113.json"),
		filepath.Join("screen113", "design_summary.csv"),
		filepath.Join("screen113", "edge_additions.csv"),
		filepath.Join("screen113", "SHA256SUMS"),
		filepath.Join("baselines", "baselines.json"),
		filepath.Join("baselines", "baselines.csv"),
		filepath.Join("baselines", "SHA256SUMS"),
		filepath.Join("manifest", "confirmation_manifest.json"),
		filepath.Join("manifest", "power_curve.csv"),
		filepath.Join("manifest", "SHA256SUMS"),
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

	raw, err := os.ReadFile(filepath.Join(tmp, "manifest", "confirmation_manifest.json"))
	if err != nil {
		t.Fatalf("read sealed manifest: %v", err)
	}
	if !strings.Contains(string(raw), `"accord_approved": true`) {
		t.Fatalf("expected accord_approved: true in sealed manifest")
	}
	decoded, err := manifest.DecodeConfirmationManifest(raw)
	if err != nil {
		t.Fatalf("DecodeConfirmationManifest: %v", err)
	}
	if err := decoded.VerifyFrozenForConfirmation(); err != nil {
		t.Fatalf("VerifyFrozenForConfirmation: %v", err)
	}
}
