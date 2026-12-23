package visual

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RenderReport formats res as a concise, evidence-cited Markdown report.
func RenderReport(res *PanelResult) string {
	var b strings.Builder
	b.WriteString("# Pkg 08 Visual Panel — Blinded Fresh-Reader Report\n\n")
	fmt.Fprintf(&b, "- **Schema:** `%s`\n", res.Schema)
	fmt.Fprintf(&b, "- **ExecutionMode:** `%s`\n", res.ExecutionMode)
	fmt.Fprintf(&b, "- **RunPhase:** `%s`\n", res.RunPhase)
	fmt.Fprintf(&b, "- **Local Qwen3 Probe:** reachable=`%v` (%s)\n", res.Probe.Reachable, res.Probe.Detail)
	fmt.Fprintf(&b, "- **Testdata Manifest SHA-256:** `%s`\n", res.TestdataManifestSHA)
	fmt.Fprintf(&b, "- **Matches Archived results.json:** `%v`\n", res.MatchesArchivedJSON)
	fmt.Fprintf(&b, "- **Frozen Trials Digest:** `%s`\n", res.FrozenTrialsDigest)
	fmt.Fprintf(&b, "- **Varied Trials Digest:** `%s`\n", res.VariedTrialsDigest)
	fmt.Fprintf(&b, "- **Summary Digest:** `%s`\n\n", res.SummaryDigest)

	b.WriteString("## Experiment 1: Frozen Reader vs Varied Evidence\n\n")
	fmt.Fprintf(&b, "Frozen reader: `%s` (`%s`, version `%s`, weights `%s`, domain `%s/%s/%s/%s`).\n\n",
		res.FrozenReaderCard.Identity.ID,
		res.FrozenReaderCard.Identity.Name,
		res.FrozenReaderCard.Identity.Version,
		res.FrozenReaderCard.Identity.WeightsDigest,
		res.FrozenReaderCard.Domain.Provider,
		res.FrozenReaderCard.Domain.ModelFamily,
		res.FrozenReaderCard.Domain.HostCluster,
		res.FrozenReaderCard.Domain.ServiceEndpoint,
	)
	b.WriteString("| Study | Memory Arm | Correct | Cited | Direct | Lookup | Join | Absent | Failures | Timeouts | Unsupported | Accuracy |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, am := range res.ArmMetrics {
		fmt.Fprintf(&b, "| %s | %s | %d/%d | %d | %d | %d | %d | %d | %d | %d | %d | %.1f%% |\n",
			am.Study, am.MemoryArm, am.Correct, am.Total, am.Cited,
			am.Direct, am.Lookup, am.Join, am.Absent,
			am.Failures, am.Timeouts, am.Unsupported, am.Accuracy*100)
	}

	b.WriteString("\n### Paired Luna vs Qwen Comparison\n\n")
	b.WriteString("| Study | Luna Only | Qwen Only | Both | Neither | Total |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|\n")
	for _, pm := range res.PairedMetrics {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d |\n",
			pm.Study, pm.AOnly, pm.BOnly, pm.Both, pm.Neither, pm.Total)
	}

	b.WriteString("\n## Experiment 2: Frozen Evidence vs Varied Readers (FailureDomain Diversity)\n\n")
	b.WriteString("| Reader ID | Provider | Model Family | Host Cluster | Correct | Cited | Failures | Accuracy |\n")
	b.WriteString("|---|---|---|---|---:|---:|---:|---:|\n")
	for _, rm := range res.ReaderMetrics {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %d/%d | %d | %d | %.1f%% |\n",
			rm.ReaderID, rm.FailureDomain.Provider, rm.FailureDomain.ModelFamily,
			rm.FailureDomain.HostCluster, rm.Correct, rm.Total, rm.Cited,
			rm.Failures, rm.Accuracy*100)
	}

	b.WriteString("\n### Common-Source FailureDomain Conflicts Detected\n\n")
	if len(res.CommonSourceConflicts) == 0 {
		b.WriteString("None detected.\n")
	} else {
		b.WriteString("| Reader A | Reader B | Conflict Reason |\n")
		b.WriteString("|---|---|---|\n")
		for _, c := range res.CommonSourceConflicts {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", c.ReaderA, c.ReaderB, c.Reason)
		}
	}

	return b.String()
}

// WriteResults writes visual_panel.json, report.md, and SHA256SUMS into dir.
func WriteResults(dir string, res *PanelResult) error {
	if res == nil {
		return fmt.Errorf("%w: nil PanelResult", ErrInvalidConfig)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create results dir: %w", err)
	}

	jsonBytes, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal visual_panel.json: %w", err)
	}
	jsonBytes = append(jsonBytes, '\n')

	reportBytes := []byte(RenderReport(res))

	jsonPath := filepath.Join(dir, "visual_panel.json")
	reportPath := filepath.Join(dir, "report.md")
	sumsPath := filepath.Join(dir, "SHA256SUMS")

	if err := os.WriteFile(jsonPath, jsonBytes, 0o644); err != nil {
		return fmt.Errorf("write visual_panel.json: %w", err)
	}
	if err := os.WriteFile(reportPath, reportBytes, 0o644); err != nil {
		return fmt.Errorf("write report.md: %w", err)
	}

	reportSum := sha256.Sum256(reportBytes)
	jsonSum := sha256.Sum256(jsonBytes)
	sums := fmt.Sprintf("%s  report.md\n%s  visual_panel.json\n",
		hex.EncodeToString(reportSum[:]),
		hex.EncodeToString(jsonSum[:]),
	)
	if err := os.WriteFile(sumsPath, []byte(sums), 0o644); err != nil {
		return fmt.Errorf("write SHA256SUMS: %w", err)
	}
	return nil
}
