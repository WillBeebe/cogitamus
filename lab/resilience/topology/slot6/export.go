package slot6

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// Validate checks internal structural consistency of cat before export or digest.
func (cat Catalog) Validate() error {
	if cat.Schema != SchemaVersion {
		return fmt.Errorf("%w: unexpected catalog schema %q", ErrInvalidConfig, cat.Schema)
	}
	if cat.ContractVersion != spec.ContractVersion {
		return fmt.Errorf("%w: unexpected contract version %q", ErrInvalidConfig, cat.ContractVersion)
	}
	if err := cat.Config.Validate(); err != nil {
		return err
	}
	if len(cat.Topologies) == 0 {
		return fmt.Errorf("%w: catalog contains zero topologies", ErrInvalidConfig)
	}
	for _, tc := range cat.Topologies {
		if len(tc.Subsets) != MaskCount {
			return fmt.Errorf("%w: topology %s has %d subsets, want %d", ErrInvalidConfig, tc.Intact.Kind, len(tc.Subsets), MaskCount)
		}
		if len(tc.ByLossCount) != SlotCount+1 {
			return fmt.Errorf("%w: topology %s has %d loss summaries, want %d", ErrInvalidConfig, tc.Intact.Kind, len(tc.ByLossCount), SlotCount+1)
		}
	}
	return nil
}

// MarshalCatalogJSON serializes cat into deterministic formatted JSON.
func MarshalCatalogJSON(cat Catalog) ([]byte, error) {
	if err := cat.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cat); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteCatalogJSON writes deterministic formatted JSON for cat to w.
func WriteCatalogJSON(w io.Writer, cat Catalog) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidConfig)
	}
	data, err := MarshalCatalogJSON(cat)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// CatalogDigest computes the deterministic lowercase 64-hex SHA-256 digest of cat.
func CatalogDigest(cat Catalog) (string, error) {
	return spec.CanonicalDigest(cat)
}

var subsetCSVHeaders = []string{
	"topology_kind",
	"topology_name",
	"mask",
	"loss_count",
	"offline_slots",
	"surviving_slots",
	"surviving_count",
	"surviving_edges",
	"component_count",
	"is_connected",
	"traversal_agreed",
	"isolated_singletons",
	"empty_survivor_set",
	"min_surviving_degree",
	"busiest_degree_slot",
	"busiest_degree",
	"busiest_betweenness_slot",
	"busiest_betweenness",
	"diameter",
	"mean_shortest_path",
	"min_vertex_cut",
	"max_reachable_observer_roots",
	"serviceable_tasks",
	"stranded_service_fraction",
	"rootless_survivor_fraction",
	"native_per_link_cap",
	"native_surviving_agg_cap",
	"native_min_cut_throughput",
	"native_mean_pairwise_max_flow",
	"native_bottleneck_util",
	"native_bottleneck_edge",
	"native_serviceable_demand",
	"native_max_sustainable_demand",
	"native_admitted_tasks",
	"equal_per_link_cap",
	"equal_surviving_agg_cap",
	"equal_min_cut_throughput",
	"equal_mean_pairwise_max_flow",
	"equal_bottleneck_util",
	"equal_bottleneck_edge",
	"equal_serviceable_demand",
	"equal_max_sustainable_demand",
	"equal_admitted_tasks",
}

// WriteSubsetsCSV writes all per-subset rows across all topologies in cat as deterministic CSV.
func WriteSubsetsCSV(w io.Writer, cat Catalog) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidConfig)
	}
	if err := cat.Validate(); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(subsetCSVHeaders); err != nil {
		return err
	}

	for _, tc := range cat.Topologies {
		for _, s := range tc.Subsets {
			c := s.Connectivity
			row := []string{
				string(s.TopologyKind),
				s.TopologyName,
				strconv.Itoa(int(c.OfflineMask)),
				strconv.Itoa(c.LossCount),
				joinSlots(c.OfflineSlots),
				joinSlots(c.SurvivingSlots),
				strconv.Itoa(c.SurvivingCount),
				strconv.Itoa(c.SurvivingEdgeCount),
				strconv.Itoa(c.ComponentCount),
				strconv.FormatBool(c.IsConnected),
				strconv.FormatBool(c.TraversalAgreement),
				joinSlots(c.IsolatedSingletons),
				strconv.FormatBool(c.EmptySurvivorSet),
				strconv.Itoa(c.MinSurvivingDegree),
				string(s.BusiestDegreeSlot),
				strconv.Itoa(s.BusiestDegree),
				string(s.BusiestBetweenSlot),
				formatFloat6(s.BusiestBetweenness),
				strconv.Itoa(s.Diameter),
				formatFloat6(s.MeanShortestPath),
				strconv.Itoa(c.MinVertexCut),
				strconv.Itoa(s.Service.MaxReachableObserverRoots),
				strconv.Itoa(s.Service.ServiceableTaskCount),
				formatFloat6(s.Service.StrandedServiceFraction),
				formatFloat6(s.Service.RootlessSurvivorFraction),
				formatFloat6(s.Native.PerLinkCapacity),
				formatFloat6(s.Native.SurvivingAggregateCapacity),
				formatFloat6(s.Native.MinCutThroughput),
				formatFloat6(s.Native.MeanPairwiseMaxFlow),
				formatFloat6(s.Native.BottleneckUtilization),
				s.Native.BottleneckEdge,
				formatFloat6(s.Native.ServiceableDemand),
				formatFloat6(s.Native.MaxSustainableDemand),
				strconv.Itoa(s.Native.CapacityAdmittedTasks),
				formatFloat6(s.EqualTotal.PerLinkCapacity),
				formatFloat6(s.EqualTotal.SurvivingAggregateCapacity),
				formatFloat6(s.EqualTotal.MinCutThroughput),
				formatFloat6(s.EqualTotal.MeanPairwiseMaxFlow),
				formatFloat6(s.EqualTotal.BottleneckUtilization),
				s.EqualTotal.BottleneckEdge,
				formatFloat6(s.EqualTotal.ServiceableDemand),
				formatFloat6(s.EqualTotal.MaxSustainableDemand),
				strconv.Itoa(s.EqualTotal.CapacityAdmittedTasks),
			}
			if err := cw.Write(row); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// FormatSubsetsCSV returns the deterministic CSV encoding of all per-subset rows in cat.
func FormatSubsetsCSV(cat Catalog) (string, error) {
	var buf bytes.Buffer
	if err := WriteSubsetsCSV(&buf, cat); err != nil {
		return "", err
	}
	return buf.String(), nil
}

var lossSummaryCSVHeaders = []string{
	"topology_kind",
	"topology_name",
	"loss_count",
	"subset_count",
	"connected_count",
	"connected_fraction",
	"all_traversals_agreed",
	"mean_surviving_count",
	"mean_surviving_edges",
	"mean_components",
	"mean_isolated_singletons",
	"min_of_min_surviving_degree",
	"mean_min_surviving_degree",
	"min_surviving_vertex_cut",
	"mean_diameter",
	"mean_shortest_path",
	"mean_reachable_observer_roots",
	"mean_serviceable_tasks",
	"mean_stranded_service_fraction",
	"native_per_link_cap",
	"native_mean_surviving_agg_cap",
	"native_mean_min_cut_throughput",
	"native_mean_pairwise_max_flow",
	"native_mean_bottleneck_util",
	"native_mean_serviceable_demand",
	"native_mean_max_sustainable_demand",
	"equal_per_link_cap",
	"equal_mean_surviving_agg_cap",
	"equal_mean_min_cut_throughput",
	"equal_mean_pairwise_max_flow",
	"equal_mean_bottleneck_util",
	"equal_mean_serviceable_demand",
	"equal_mean_max_sustainable_demand",
}

// WriteLossSummaryCSV writes aggregated k=0..6 summaries across all topologies as deterministic CSV.
func WriteLossSummaryCSV(w io.Writer, cat Catalog) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidConfig)
	}
	if err := cat.Validate(); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(lossSummaryCSVHeaders); err != nil {
		return err
	}
	for _, tc := range cat.Topologies {
		for _, ls := range tc.ByLossCount {
			row := []string{
				string(ls.TopologyKind),
				ls.TopologyName,
				strconv.Itoa(ls.LossCount),
				strconv.Itoa(ls.SubsetCount),
				strconv.Itoa(ls.ConnectedCount),
				formatFloat6(ls.ConnectedFraction),
				strconv.FormatBool(ls.AllSubsetsTraversalAgreed),
				formatFloat6(ls.MeanSurvivingCount),
				formatFloat6(ls.MeanSurvivingEdges),
				formatFloat6(ls.MeanComponents),
				formatFloat6(ls.MeanIsolatedSingletons),
				strconv.Itoa(ls.MinOfMinSurvivingDegree),
				formatFloat6(ls.MeanMinSurvivingDegree),
				strconv.Itoa(ls.MinSurvivingVertexCut),
				formatFloat6(ls.MeanDiameter),
				formatFloat6(ls.MeanShortestPath),
				formatFloat6(ls.MeanReachableObserverRoots),
				formatFloat6(ls.MeanServiceableTasks),
				formatFloat6(ls.MeanStrandedServiceFraction),
				formatFloat6(ls.Native.PerLinkCapacity),
				formatFloat6(ls.Native.MeanSurvivingAggregateCapacity),
				formatFloat6(ls.Native.MeanMinCutThroughput),
				formatFloat6(ls.Native.MeanPairwiseMaxFlow),
				formatFloat6(ls.Native.MeanBottleneckUtilization),
				formatFloat6(ls.Native.MeanServiceableDemand),
				formatFloat6(ls.Native.MeanMaxSustainableDemand),
				formatFloat6(ls.EqualTotal.PerLinkCapacity),
				formatFloat6(ls.EqualTotal.MeanSurvivingAggregateCapacity),
				formatFloat6(ls.EqualTotal.MeanMinCutThroughput),
				formatFloat6(ls.EqualTotal.MeanPairwiseMaxFlow),
				formatFloat6(ls.EqualTotal.MeanBottleneckUtilization),
				formatFloat6(ls.EqualTotal.MeanServiceableDemand),
				formatFloat6(ls.EqualTotal.MeanMaxSustainableDemand),
			}
			if err := cw.Write(row); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// FormatLossSummaryCSV returns the deterministic CSV encoding of all k=0..6 loss summaries.
func FormatLossSummaryCSV(cat Catalog) (string, error) {
	var buf bytes.Buffer
	if err := WriteLossSummaryCSV(&buf, cat); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// FormatMarkdownSummary renders a deterministic human-readable Markdown report
// covering intact verification, k=0..6 Native vs Equal-Total comparisons, and witnesses.
func FormatMarkdownSummary(cat Catalog) (string, error) {
	if err := cat.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Cogitamus Pkg 07: 6-Slot Topology Exhaustive 64-Subset Catalog\n\n")
	fmt.Fprintf(&b, "- Schema: `%s` (`%s`)\n", cat.Schema, cat.ContractVersion)
	fmt.Fprintf(&b, "- Slots (0..5): `%s`\n", joinSlots(cat.Slots[:]))
	fmt.Fprintf(&b, "- Native link capacity: `%.2f` units/link | Equal-total budget: `%.2f` units | Demand/pair: `%.2f`\n",
		cat.Config.NativeLinkCapacity, cat.Config.EqualTotalBudget, cat.Config.DemandPerPair)
	fmt.Fprintf(&b, "- Total subset evaluations: `%d` | BFS/DFS/Union-Find cross-validation agreed on all subsets: `%v`\n\n",
		cat.TotalEvaluatedMasks, cat.All256TraversalsOK)

	b.WriteString("## 1. Intact Topology Verification (k = 0)\n\n")
	b.WriteString("| Topology | Links | Degree Profile | Triangles | kappa(G) | Diam | Mean SP | Native Cap (Link/Agg) | Equal Cap (Link/Agg) | Native MinCut / Sust | Equal MinCut / Sust |\n")
	b.WriteString("|---|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, tc := range cat.Topologies {
		in := tc.Intact
		k0 := tc.Subsets[0]
		degProf := fmt.Sprintf("[%d..%d]", in.MinDegree, in.MaxDegree)
		if in.IsRegular {
			degProf = fmt.Sprintf("%d-regular", in.RegularDegree)
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %d | %d | %d | %.3f | %.1f / %.1f | %.1f / %.1f | %.2f / %.2f | %.2f / %.2f |\n",
			in.Name, in.EdgeCount, degProf, in.TriangleCount, in.MinVertexCut, in.Diameter, in.MeanShortestPath,
			k0.Native.PerLinkCapacity, k0.Native.IntactAggregateCapacity,
			k0.EqualTotal.PerLinkCapacity, k0.EqualTotal.IntactAggregateCapacity,
			k0.Native.MinCutThroughput, k0.Native.MaxSustainableDemand,
			k0.EqualTotal.MinCutThroughput, k0.EqualTotal.MaxSustainableDemand,
		)
	}

	b.WriteString("\n## 2. Exhaustive Loss-Count Summary (k = 0..6, Native vs Equal-Total)\n\n")
	b.WriteString("| Topology | k | Subsets | Conn % | Mean Edges | Mean Tasks | Stranded | Nat Cap | Nat MeanFlow | Nat Util | Nat ServDem | Eq Cap | Eq MeanFlow | Eq Util | Eq ServDem |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, tc := range cat.Topologies {
		for _, ls := range tc.ByLossCount {
			fmt.Fprintf(&b, "| %s | %d | %d | %.1f%% | %.2f | %.2f | %.3f | %.2f | %.2f | %.3f | %.2f | %.2f | %.2f | %.3f | %.2f |\n",
				ls.TopologyName, ls.LossCount, ls.SubsetCount, ls.ConnectedFraction*100.0,
				ls.MeanSurvivingEdges, ls.MeanServiceableTasks, ls.MeanStrandedServiceFraction,
				ls.Native.MeanSurvivingAggregateCapacity, ls.Native.MeanPairwiseMaxFlow, ls.Native.MeanBottleneckUtilization, ls.Native.MeanServiceableDemand,
				ls.EqualTotal.MeanSurvivingAggregateCapacity, ls.EqualTotal.MeanPairwiseMaxFlow, ls.EqualTotal.MeanBottleneckUtilization, ls.EqualTotal.MeanServiceableDemand,
			)
		}
	}

	b.WriteString("\n## 3. Diagnostic Witnesses\n\n")
	b.WriteString("| Topology | Witness | Mask | k | Offline | Surviving | Comps | Conn | Singletons | Max Roots | Tasks |\n")
	b.WriteString("|---|---|---:|---:|---|---|---:|---|---|---:|---:|\n")
	for _, tc := range cat.Topologies {
		for _, w := range tc.Witnesses {
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %s | %s | %d | %v | %s | %d | %d |\n",
				tc.Intact.Name, w.Label, w.OfflineMask, w.LossCount,
				emptyDash(joinSlots(w.OfflineSlots)),
				emptyDash(joinSlots(w.SurvivingSlots)),
				w.ComponentCount, w.IsConnected,
				emptyDash(joinSlots(w.IsolatedSingletons)),
				w.MaxReachableRoots, w.ServiceableTaskCount,
			)
		}
	}

	return b.String(), nil
}

// WriteMarkdownSummary writes FormatMarkdownSummary(cat) to w.
func WriteMarkdownSummary(w io.Writer, cat Catalog) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidConfig)
	}
	md, err := FormatMarkdownSummary(cat)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, md)
	return err
}

func joinSlots(slots []spec.SlotID) string {
	if len(slots) == 0 {
		return ""
	}
	parts := make([]string, len(slots))
	for i, s := range slots {
		parts[i] = string(s)
	}
	return strings.Join(parts, "+")
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func formatFloat6(v float64) string {
	return strconv.FormatFloat(normalizeZero(v), 'f', 6, 64)
}
