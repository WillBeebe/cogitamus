package trefoil18

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// StudyConfig configures RunFullStudy.
type StudyConfig struct {
	RewireSeeds  []uint64     `json:"rewire_seeds,omitempty"`
	CapacityMode CapacityMode `json:"capacity_mode,omitempty"`
}

// TopologyAuditEntry pairs a graph's structural invariants with its exhaustive
// 4,048-state loss catalog and canonical catalog digest.
type TopologyAuditEntry struct {
	Invariants    StructuralInvariants `json:"invariants"`
	Catalog       *LossCatalog         `json:"catalog"`
	CatalogDigest string               `json:"catalog_digest"`
}

// StudyReport holds the complete deterministic Pkg 07 Trefoil-18 audit.
type StudyReport struct {
	Schema             string                   `json:"schema"`
	ContractVersion    string                   `json:"contract_version"`
	CapacityMode       CapacityMode             `json:"capacity_mode"`
	Trefoil            TopologyAuditEntry       `json:"trefoil"`
	FiveNeighborCuts   FiveNeighborCutSweep     `json:"five_neighbor_cuts"`
	SeededRewires      []TopologyAuditEntry     `json:"seeded_rewires"`
	CentralHub         TopologyAuditEntry       `json:"central_hub"`
	CapacityComparison HubAndCapacityComparison `json:"capacity_comparison"`
	MacroDrills        MacroFailureDrills       `json:"macro_drills"`
	ReportDigest       string                   `json:"report_digest"`
}

// RunFullStudy executes the entire Pkg 07 verification suite:
//   - Proposed 18-slot / 45-link Trefoil invariant verification & 4,047-subset catalog
//   - Explicit 5-neighbor cut N(v) demonstration across all 18 vertices
//   - >= 5 ChaCha8-seeded connected 5-regular rewires with full 4,047-subset catalogs
//   - Central Hub 18-slot topology with 4,047-subset catalog & equal-total-capacity comparison
//   - Macro-failure drills (whole neighborhood X, shared-provider X/Y/Z, dual-coordinator & partition)
func RunFullStudy(cfg StudyConfig) (*StudyReport, error) {
	capMode := cfg.CapacityMode
	if capMode == "" {
		capMode = CapacityNative
	}
	switch capMode {
	case CapacityNative, CapacityEqualTotal, CapacityChargedHub:
	default:
		return nil, fmt.Errorf("%w: unsupported capacity mode %q", ErrInvalidConfig, capMode)
	}

	trefoil, err := BuildProposedTrefoil18()
	if err != nil {
		return nil, err
	}
	trefoilEntry, err := auditTopology(trefoil, capMode)
	if err != nil {
		return nil, err
	}

	cuts, err := DemonstrateFiveNeighborCuts(trefoil, capMode)
	if err != nil {
		return nil, err
	}

	rewireGraphs, err := GenerateSeededRewires(cfg.RewireSeeds)
	if err != nil {
		return nil, err
	}
	rewireEntries := make([]TopologyAuditEntry, 0, len(rewireGraphs))
	for _, rw := range rewireGraphs {
		entry, err := auditTopology(rw, capMode)
		if err != nil {
			return nil, err
		}
		rewireEntries = append(rewireEntries, entry)
	}

	hub, err := BuildCentralHub18(capMode)
	if err != nil {
		return nil, err
	}
	hubEntry, err := auditTopology(hub, capMode)
	if err != nil {
		return nil, err
	}

	capComp, err := CompareHubAndEqualCapacity(trefoil, rewireGraphs)
	if err != nil {
		return nil, err
	}

	drills, err := RunMacroFailureDrills(trefoil, rewireGraphs, hub, capMode)
	if err != nil {
		return nil, err
	}

	rep := &StudyReport{
		Schema:             ReportSchema,
		ContractVersion:    ContractVersion,
		CapacityMode:       capMode,
		Trefoil:            trefoilEntry,
		FiveNeighborCuts:   cuts,
		SeededRewires:      rewireEntries,
		CentralHub:         hubEntry,
		CapacityComparison: capComp,
		MacroDrills:        drills,
	}
	digest, err := computeStudyReportDigest(rep)
	if err != nil {
		return nil, err
	}
	rep.ReportDigest = digest
	return rep, nil
}

func auditTopology(g *Graph, capMode CapacityMode) (TopologyAuditEntry, error) {
	inv, err := ComputeInvariants(g)
	if err != nil {
		return TopologyAuditEntry{}, err
	}
	cat, err := RunExhaustiveLossCatalog(g, capMode)
	if err != nil {
		return TopologyAuditEntry{}, err
	}
	csvBytes, err := ExportCatalogCSV(cat)
	if err != nil {
		return TopologyAuditEntry{}, err
	}
	return TopologyAuditEntry{
		Invariants:    inv,
		Catalog:       cat,
		CatalogDigest: spec.SHA256Hex(csvBytes),
	}, nil
}

func computeStudyReportDigest(rep *StudyReport) (string, error) {
	cp := *rep
	cp.ReportDigest = ""
	raw, err := json.Marshal(cp)
	if err != nil {
		return "", err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return "", err
	}
	return spec.CanonicalDigest(generic)
}

// ExportReportJSON serializes rep into deterministic indented JSON (HTML escaping off).
func ExportReportJSON(rep *StudyReport) ([]byte, error) {
	if rep == nil {
		return nil, fmt.Errorf("%w: nil StudyReport", ErrInvalidConfig)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportCanonicalReportJSON serializes rep into canonical compact JSON with sorted keys.
func ExportCanonicalReportJSON(rep *StudyReport) ([]byte, error) {
	if rep == nil {
		return nil, fmt.Errorf("%w: nil StudyReport", ErrInvalidConfig)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	return spec.CanonicalJSON(generic)
}

// ExportCatalogCSV exports all 4,048 states in cat as deterministic CSV.
func ExportCatalogCSV(cat *LossCatalog) ([]byte, error) {
	if cat == nil {
		return nil, fmt.Errorf("%w: nil LossCatalog", ErrInvalidConfig)
	}
	if len(cat.Subsets) == 0 {
		return nil, fmt.Errorf("%w: empty LossCatalog subsets", ErrInvalidConfig)
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"graph_name",
		"k",
		"removed",
		"surviving_count",
		"connected",
		"component_count",
		"component_sizes",
		"min_surviving_degree",
		"max_surviving_degree",
		"max_degree_vertex",
		"max_betweenness_vertex",
		"max_betweenness_load",
		"singleton_count",
		"bridge_count",
		"reachable_distinct_sources",
		"reachable_neighborhoods",
		"serviceable_tasks",
		"eligible_surviving_tasks",
		"stranded_service_fraction",
		"lost_workload_fraction",
		"max_link_utilization",
		"max_node_queue_utilization",
		"traversal_cross_validated",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, rec := range cat.Subsets {
		row := []string{
			cat.GraphName,
			strconv.Itoa(rec.LossCount),
			joinInts(rec.Removed, ";"),
			strconv.Itoa(rec.SurvivingCount),
			strconv.FormatBool(rec.Connected),
			strconv.Itoa(rec.ComponentCount),
			joinInts(rec.ComponentSizes, ";"),
			strconv.Itoa(rec.MinSurvivingDegree),
			strconv.Itoa(rec.MaxSurvivingDegree),
			strconv.Itoa(rec.MaxDegreeVertex),
			strconv.Itoa(rec.MaxBetweennessVertex),
			fmt.Sprintf("%.6f", rec.MaxBetweennessLoad),
			strconv.Itoa(rec.SingletonCount),
			strconv.Itoa(rec.BridgeCount),
			strconv.Itoa(rec.ReachableDistinctSources),
			strconv.Itoa(rec.ReachableNeighborhoods),
			strconv.Itoa(rec.ServiceableTasks),
			strconv.Itoa(rec.EligibleSurvivingTasks),
			fmt.Sprintf("%.6f", rec.StrandedServiceFraction),
			fmt.Sprintf("%.6f", rec.LostWorkloadFraction),
			fmt.Sprintf("%.6f", rec.MaxLinkUtilization),
			fmt.Sprintf("%.6f", rec.MaxNodeQueueUtilization),
			strconv.FormatBool(rec.TraversalCrossValidated),
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportComparisonCSV exports a deterministic comparison table across Trefoil-18,
// all seeded 5-regular rewires, and the Central Hub topology.
func ExportComparisonCSV(rep *StudyReport) ([]byte, error) {
	if rep == nil {
		return nil, fmt.Errorf("%w: nil StudyReport", ErrInvalidConfig)
	}
	entries := make([]TopologyAuditEntry, 0, 2+len(rep.SeededRewires))
	entries = append(entries, rep.Trefoil)
	entries = append(entries, rep.SeededRewires...)
	entries = append(entries, rep.CentralHub)

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"graph_name",
		"graph_kind",
		"vertices",
		"edges",
		"min_degree",
		"max_degree",
		"triangles",
		"diameter",
		"avg_shortest_path",
		"max_betweenness_vertex",
		"max_betweenness_load",
		"exact_kappa",
		"k1_connected_rate",
		"k2_connected_rate",
		"k3_connected_rate",
		"k4_connected_rate",
		"k4_worst_stranded_fraction",
		"catalog_digest",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Catalog == nil {
			return nil, fmt.Errorf("%w: topology %q missing catalog", ErrInvalidConfig, e.Invariants.GraphName)
		}
		inv := e.Invariants
		cat := e.Catalog
		row := []string{
			inv.GraphName,
			inv.GraphKind,
			strconv.Itoa(inv.VertexCount),
			strconv.Itoa(inv.EdgeCount),
			strconv.Itoa(inv.MinDegree),
			strconv.Itoa(inv.MaxDegree),
			strconv.Itoa(inv.TriangleCount),
			strconv.Itoa(inv.Diameter),
			fmt.Sprintf("%.6f", inv.AvgShortestPath),
			strconv.Itoa(inv.MaxBetweennessVertex),
			fmt.Sprintf("%.6f", inv.MaxBetweennessLoad),
			strconv.Itoa(inv.ExactKappa),
			fmt.Sprintf("%.6f", cat.ByK[1].ConnectedRate),
			fmt.Sprintf("%.6f", cat.ByK[2].ConnectedRate),
			fmt.Sprintf("%.6f", cat.ByK[3].ConnectedRate),
			fmt.Sprintf("%.6f", cat.ByK[4].ConnectedRate),
			fmt.Sprintf("%.6f", cat.ByK[4].WorstStrandedServiceFraction),
			e.CatalogDigest,
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportReportMarkdown formats a deterministic, evidence-backed Markdown summary of rep.
func ExportReportMarkdown(rep *StudyReport) (string, error) {
	if rep == nil {
		return "", fmt.Errorf("%w: nil StudyReport", ErrInvalidConfig)
	}
	if rep.Trefoil.Catalog == nil || rep.CentralHub.Catalog == nil {
		return "", fmt.Errorf("%w: incomplete StudyReport catalogs", ErrInvalidConfig)
	}

	var sb strings.Builder
	tInv := rep.Trefoil.Invariants
	tCat := rep.Trefoil.Catalog

	fmt.Fprintf(&sb, "# Trefoil-18 Topology Audit (%s)\n\n", rep.Schema)
	fmt.Fprintf(&sb, "- **Contract Version:** `%s`\n", rep.ContractVersion)
	fmt.Fprintf(&sb, "- **Capacity Mode:** `%s`\n", rep.CapacityMode)
	fmt.Fprintf(&sb, "- **Report Digest:** `%s`\n\n", rep.ReportDigest)

	sb.WriteString("## 1. Proposed Trefoil-18 Structural Invariants\n\n")
	fmt.Fprintf(&sb, "- Vertices: `%d`, Edges: `%d`, Regular degree: `%v` (`deg=%d`), Self-loops: `%d`, Multiedges: `%d`\n",
		tInv.VertexCount, tInv.EdgeCount, tInv.IsRegular, tInv.RegularDegree, tInv.SelfLoopCount, tInv.MultiEdgeCount)
	fmt.Fprintf(&sb, "- Triangles: `%d`, Diameter: `%d`, Radius: `%d`, Avg shortest path: `%.4f`\n",
		tInv.TriangleCount, tInv.Diameter, tInv.Radius, tInv.AvgShortestPath)
	fmt.Fprintf(&sb, "- Peak betweenness vertex: `%d` (load `%.4f`), Exact vertex connectivity `kappa`: `%d`\n\n",
		tInv.MaxBetweennessVertex, tInv.MaxBetweennessLoad, tInv.ExactKappa)

	sb.WriteString("## 2. Exhaustive 4,047-Subset Loss Catalog (Trefoil-18)\n\n")
	fmt.Fprintf(&sb, "- Total states audited: `%d` (`%d` nonempty subsets), traversal cross-validation mismatches: `%d`, all `k=1..4` connected: `%v`\n\n",
		tCat.TotalStates, tCat.NonEmptySubsets, tCat.CrossValidationMismatches, tCat.AllThrough4Connected)
	sb.WriteString("| k | Subsets | Connected | Disconnected | Worst Min Deg | Peak Betweenness Load (v) | Min Sources | Worst Stranded Frac |\n")
	sb.WriteString("|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, st := range tCat.ByK {
		fmt.Fprintf(&sb, "| %d | %d | %d | %d | %d | %.2f (v%d) | %d | %.4f |\n",
			st.K, st.SubsetCount, st.ConnectedCount, st.DisconnectedCount,
			st.WorstMinSurvivingDegree, st.PeakBetweennessLoad, st.PeakBetweennessVertex,
			st.MinReachableSources, st.WorstStrandedServiceFraction)
	}
	sb.WriteString("\n")

	pc := rep.FiveNeighborCuts.PrimaryCut
	sb.WriteString("## 3. Explicit 5-Neighbor Cut Demonstration\n\n")
	fmt.Fprintf(&sb, "- Primary cut `N(%d)` (%s): removed `%v`, connected=`%v`, components=`%v`, target degree=`%d` (singleton=`%v`), remaining 12 connected=`%v`\n",
		pc.TargetVertex, pc.TargetLabel, pc.RemovedNeighbors, pc.Connected, pc.ComponentSizes,
		pc.TargetSurvivingDegree, pc.TargetIsSingleton, pc.Remaining12Connected)
	fmt.Fprintf(&sb, "- All 18 vertices `N(v)` isolating 5-cuts: `%v`, remaining 12 connected for all 18: `%v`, proven `kappa`: `%d`\n\n",
		rep.FiveNeighborCuts.All18AreIsolating5, rep.FiveNeighborCuts.All18LeaveRestConn, rep.FiveNeighborCuts.ProvenKappa)

	sb.WriteString("## 4. Topology Comparison (Trefoil vs Seeded 5-Regular Rewires vs Central Hub)\n\n")
	sb.WriteString("| Topology | Edges | Deg | Triangles | Diameter | Avg Path | Max Betw | Kappa | k=1 Conn | k=4 Conn |\n")
	sb.WriteString("|---|---:|---|---:|---:|---:|---:|---:|---:|---:|\n")
	allEntries := make([]TopologyAuditEntry, 0, 2+len(rep.SeededRewires))
	allEntries = append(allEntries, rep.Trefoil)
	allEntries = append(allEntries, rep.SeededRewires...)
	allEntries = append(allEntries, rep.CentralHub)
	for _, e := range allEntries {
		inv := e.Invariants
		cat := e.Catalog
		fmt.Fprintf(&sb, "| %s | %d | %d..%d | %d | %d | %.4f | %.2f | %d | %.4f | %.4f |\n",
			inv.GraphName, inv.EdgeCount, inv.MinDegree, inv.MaxDegree, inv.TriangleCount,
			inv.Diameter, inv.AvgShortestPath, inv.MaxBetweennessLoad, inv.ExactKappa,
			cat.ByK[1].ConnectedRate, cat.ByK[4].ConnectedRate)
	}
	sb.WriteString("\n")

	sb.WriteString("\n### Hub Capacity & Equal-Total-Capacity Comparison\n\n")
	sb.WriteString("| Topology | Mode | Edges | Kappa | Healthy Served | Cong Blocked | Link Cap | Node Cap | Hub Cap | k=1 Worst Stranded |\n")
	sb.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, ce := range rep.CapacityComparison.Entries {
		fmt.Fprintf(&sb, "| %s | %s | %d | %d | %d | %d | %.1f | %.1f | %.1f | %.4f |\n",
			ce.TopologyName, ce.CapacityMode, ce.EdgeCount, ce.ExactKappa,
			ce.HealthyServiceableTasks, ce.HealthyCongestionBlocked,
			ce.ChargedTotalLinkCapacity, ce.ChargedTotalNodeCapacity, ce.ChargedHubQueueCapacity,
			ce.K1WorstStrandedFraction)
	}
	sb.WriteString("\n")

	sb.WriteString("## 5. Macro-Failure Drills\n\n")
	sb.WriteString("### Whole Neighborhood X Loss (`{0..5}`)\n\n")
	for _, r := range rep.MacroDrills.WholeNeighborhoodX {
		fmt.Fprintf(&sb, "- `%s`: surviving=`%d`, connected=`%v`, comps=`%v`, minDeg=`%d`, sources=`%d`, stranded=`%.4f`\n",
			r.TopologyName, r.SurvivingCount, r.Connected, r.ComponentSizes, r.MinSurvivingDegree, r.ReachableDistinctSources, r.StrandedServiceFraction)
	}
	sb.WriteString("\n### Shared-Provider Correlated Failure & Evidence Counterexamples\n\n")
	for _, r := range rep.MacroDrills.SharedProviderXYZ {
		fmt.Fprintf(&sb, "- `%s` (%s): connected=`%v`, sources=`%d`, serviceable=`%d`, stranded=`%.4f`, conn_zero_evid=`%v`\n",
			r.ScenarioID, r.SharedDomain, r.Connected, r.ReachableDistinctSources, r.ServiceableTasks, r.StrandedServiceFraction, r.CounterexampleConnNoEvid)
	}
	sb.WriteString("\n### Coordinator Loss & Partitioned Local Service\n\n")
	for _, r := range rep.MacroDrills.DualCoordinatorAndSplit {
		fmt.Fprintf(&sb, "- `%s`: connected=`%v`, comps=`%v`, mutations_suspended=`%v`, local_reads_preserved=`%v`, local_service=`%d/%d` (`%.4f`), fed=`%d`\n",
			r.RegimeID, r.Connected, r.ComponentSizes, r.SharedMutationsSuspended, r.LocalReadsPreserved,
			r.LocalTasksSucceeded, r.LocalTasksEligible, r.LocalServiceFraction, r.FederationTasksSucceeded)
	}

	return sb.String(), nil
}

func joinInts(xs []int, sep string) string {
	if len(xs) == 0 {
		return ""
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, sep)
}
