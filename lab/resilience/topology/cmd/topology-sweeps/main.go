// Command topology-sweeps executes Pkg 07 deterministic topology verification
// and exhaustive failure sweeps (slot6, trefoil18, capacity) and writes
// verified JSON/CSV/MD artifacts plus SHA256SUMS under lab/resilience/topology/results.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/topology/capacity"
	"github.com/WillBeebe/cogitamus/lab/resilience/topology/slot6"
	"github.com/WillBeebe/cogitamus/lab/resilience/topology/trefoil18"
)

type topoConfig struct {
	OutDir string
	Mode   string
}

func defaultTopoConfig() topoConfig {
	return topoConfig{
		OutDir: filepath.Join("lab", "resilience", "topology", "results"),
		Mode:   "all",
	}
}

func main() {
	cfg := defaultTopoConfig()
	flag.StringVar(&cfg.OutDir, "out", cfg.OutDir, "output directory for topology results")
	flag.StringVar(&cfg.Mode, "mode", cfg.Mode, "sweep mode: all|slot6|trefoil18|capacity")
	flag.Parse()

	if err := run(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "topology-sweeps failed: %v\n", err)
		os.Exit(1)
	}
}

func run(cfg topoConfig) error {
	switch cfg.Mode {
	case "all":
		if err := runSlot6(cfg.OutDir); err != nil {
			return err
		}
		if err := runTrefoil18(cfg.OutDir); err != nil {
			return err
		}
		return runCapacity(cfg.OutDir)
	case "slot6":
		return runSlot6(cfg.OutDir)
	case "trefoil18":
		return runTrefoil18(cfg.OutDir)
	case "capacity":
		return runCapacity(cfg.OutDir)
	default:
		return fmt.Errorf("unsupported -mode %q", cfg.Mode)
	}
}

func runSlot6(outRoot string) error {
	dir := filepath.Join(outRoot, "slot6")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cat, err := slot6.BuildDefaultCatalog()
	if err != nil {
		return fmt.Errorf("slot6.BuildDefaultCatalog: %w", err)
	}
	dig, err := slot6.CatalogDigest(cat)
	if err != nil {
		return err
	}
	jsonBytes, err := slot6.MarshalCatalogJSON(cat)
	if err != nil {
		return err
	}
	subsetsCSV, err := slot6.FormatSubsetsCSV(cat)
	if err != nil {
		return err
	}
	lossCSV, err := slot6.FormatLossSummaryCSV(cat)
	if err != nil {
		return err
	}
	md, err := slot6.FormatMarkdownSummary(cat)
	if err != nil {
		return err
	}

	files := map[string][]byte{
		"slot6_catalog.json": jsonBytes,
		"subsets.csv":        []byte(subsetsCSV),
		"loss_summary.csv":   []byte(lossCSV),
		"report.md":          []byte(md),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}
	fmt.Printf("slot6: topologies=%d subsets_per_topology=%d digest=%s\n",
		len(cat.Topologies), len(cat.Topologies[0].Subsets), dig)
	return nil
}

func runTrefoil18(outRoot string) error {
	dir := filepath.Join(outRoot, "trefoil18")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rep, err := trefoil18.RunFullStudy(trefoil18.StudyConfig{
		CapacityMode: trefoil18.CapacityNative,
	})
	if err != nil {
		return fmt.Errorf("trefoil18.RunFullStudy: %w", err)
	}
	prettyJSON, err := trefoil18.ExportReportJSON(rep)
	if err != nil {
		return err
	}
	canonJSON, err := trefoil18.ExportCanonicalReportJSON(rep)
	if err != nil {
		return err
	}
	catCSV, err := trefoil18.ExportCatalogCSV(rep.Trefoil.Catalog)
	if err != nil {
		return err
	}
	compCSV, err := trefoil18.ExportComparisonCSV(rep)
	if err != nil {
		return err
	}
	md, err := trefoil18.ExportReportMarkdown(rep)
	if err != nil {
		return err
	}

	files := map[string][]byte{
		"trefoil18.json":           prettyJSON,
		"trefoil18.canonical.json": canonJSON,
		"trefoil18_catalog.csv":    catCSV,
		"topology_comparison.csv":  compCSV,
		"report.md":                []byte(md),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}
	fmt.Printf("trefoil18: kappa=%d edges=%d states=%d all_through_4_conn=%v rewires=%d digest=%s\n",
		rep.Trefoil.Invariants.ExactKappa, rep.Trefoil.Invariants.EdgeCount,
		rep.Trefoil.Catalog.TotalStates, rep.Trefoil.Catalog.AllThrough4Connected,
		len(rep.SeededRewires), rep.ReportDigest)
	return nil
}

func runCapacity(outRoot string) error {
	dir := filepath.Join(outRoot, "capacity")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rep, err := capacity.RunFullStudy()
	if err != nil {
		return fmt.Errorf("capacity.RunFullStudy: %w", err)
	}
	prettyJSON, err := capacity.MarshalStudyJSON(rep)
	if err != nil {
		return err
	}
	canonJSON, err := capacity.MarshalStudyCanonicalJSON(rep)
	if err != nil {
		return err
	}
	studyCSV, err := capacity.FormatStudyCSV(rep)
	if err != nil {
		return err
	}
	expACSV, err := capacity.FormatExperimentACSV(rep.ExperimentA)
	if err != nil {
		return err
	}
	expBCSV, err := capacity.FormatExperimentBCSV(rep.ExperimentB)
	if err != nil {
		return err
	}
	minCutsCSV, err := capacity.FormatMinimalCutsCSV(rep.ExperimentC.Counterexample1.VulnerableMinimalCuts)
	if err != nil {
		return err
	}
	ce1CSV, err := capacity.FormatCounterexample1CSV(rep.ExperimentC.Counterexample1)
	if err != nil {
		return err
	}
	ce2CSV, err := capacity.FormatCounterexample2CSV(rep.ExperimentC.Counterexample2)
	if err != nil {
		return err
	}
	md := capacity.FormatStudyMarkdown(rep)

	files := map[string][]byte{
		"capacity.json":           prettyJSON,
		"capacity.canonical.json": canonJSON,
		"capacity_summary.csv":    []byte(studyCSV),
		"experiment_a.csv":        []byte(expACSV),
		"experiment_b.csv":        []byte(expBCSV),
		"minimal_cuts.csv":        []byte(minCutsCSV),
		"counterexample_1.csv":    []byte(ce1CSV),
		"counterexample_2.csv":    []byte(ce2CSV),
		"report.md":               []byte(md),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}
	ce1 := rep.ExperimentC.Counterexample1
	ce2 := rep.ExperimentC.Counterexample2
	fmt.Printf("capacity: trefoil_5conn=%v expA_arms=%d expC_ce1_conn=%v_usable=%d expC_ce2_conn=%v_local=%d/%d digest=%s\n",
		rep.TrefoilStructure.VerifiedFiveConnected,
		len(rep.ExperimentA.Arms),
		ce1.PostFaultConnectivity.Connected, ce1.PostFaultSimulation.UsableEvidenceBytes,
		ce2.PartitionConnectivity.Connected, ce2.LocalProbesSucceeded, ce2.LocalProbesTotal,
		rep.CanonicalDigest)
	return nil
}

func writeSHA256SUMS(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == "SHA256SUMS" {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	var b strings.Builder
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(b.String()), 0o644)
}
