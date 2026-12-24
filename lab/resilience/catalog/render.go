package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// MarshalCatalogJSON validates cat and encodes it as deterministic indented
// JSON with lexicographically sorted object keys and preserved integer precision.
func MarshalCatalogJSON(cat *EvidenceCatalog) ([]byte, error) {
	if cat == nil {
		return nil, fmt.Errorf("%w: nil catalog", ErrInvalidCatalog)
	}
	if err := cat.VerifyDigest(); err != nil {
		return nil, err
	}
	canon, err := spec.CanonicalJSON(*cat)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, canon, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// RenderMarkdownReport renders a deterministic, human-auditable Markdown
// synthesis covering repository pins, package receipts, L0 audit results,
// verbatim negative/inconclusive/counterexample retention, track defect traces,
// and per-environment conditional recommendations across all six environments.
func RenderMarkdownReport(cat *EvidenceCatalog) ([]byte, error) {
	if cat == nil {
		return nil, fmt.Errorf("%w: nil catalog", ErrInvalidCatalog)
	}
	if err := cat.VerifyDigest(); err != nil {
		return nil, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", cat.Title)
	fmt.Fprintf(&b, "- **Schema:** `%s` (`%s`)\n", cat.Schema, cat.ContractVersion)
	fmt.Fprintf(&b, "- **Base Revision:** `%s`\n", cat.BaseRevision)
	fmt.Fprintf(&b, "- **Catalog Digest:** `%s`\n", cat.CatalogDigest)
	fmt.Fprintf(&b, "- **L0 Invariant Audit:** passed=`%v` (AST violations=`%d`, `.py` files=`%d`, global `math/rand`=`%d`, `SHA256SUMS` manifests=`%d`, hashed=`%d`, stat-skipped=`%d`, negatives retained=`%d`, mode guardrail=`%v`)\n\n",
		cat.L0Audit.Passed,
		cat.L0Audit.ASTViolations,
		cat.L0Audit.PythonFilesFound,
		cat.L0Audit.GlobalMathRandFilesFound,
		cat.L0Audit.SHA256ManifestsChecked,
		cat.L0Audit.SHA256FilesHashed,
		cat.L0Audit.SHA256FilesStatSkipped,
		cat.L0Audit.NegativeResultsRetained,
		cat.L0Audit.ModeLabelGuardrailPassed,
	)

	b.WriteString("## 1. Repository Pins & Module Boundaries\n\n")
	b.WriteString("| Repo | Commit | Pre-Existing Requires (Dir+Indir) | Resilience Added | `go.sum` | Modules (`go list -m all` / direct+indirect) | Packages Covered |\n")
	b.WriteString("|---|---|---:|---:|:---:|---|---|\n")
	for _, rp := range cat.RepoPins {
		fmt.Fprintf(&b, "| `%s` | `%s` | %d (%d+%d) | %d | %v | `%s` | %s |\n",
			rp.ShortName, rp.Commit, rp.ExternalDepCount, len(rp.DirectExternalRequires), len(rp.IndirectExternalRequires),
			rp.ResilienceAddedDepCount, rp.HasGoSum,
			strings.Join(rp.GoListModules, ", "), strings.Join(rp.PackagesCovered, "; "))
	}
	b.WriteByte('\n')

	b.WriteString("## 2. Verified Package & Cross-Repo Receipts\n\n")
	b.WriteString("| Receipt ID | Track | Commit | Child Swarm | Report Digest | Pkgs (-race) | Execution Modes |\n")
	b.WriteString("|---|---|---|---|---|---:|---|\n")
	for _, pr := range cat.PackageReceipts {
		modes := make([]string, len(pr.ExecutionModes))
		for i, m := range pr.ExecutionModes {
			modes[i] = string(m)
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | `%s` | %d | `%s` |\n",
			pr.ID, pr.Track, pr.Commit, pr.ChildSwarmID, pr.ReportDigest, pr.PackagesPassed, strings.Join(modes, ", "))
	}
	b.WriteByte('\n')

	b.WriteString("## 3. L0 Invariant Audit & Mode-Label Accounting\n\n")
	fmt.Fprintf(&b, "- **Spec Manifest (`lab/resilience/spec/manifest.json`):** verified=`%v`, digest=`%s`\n", cat.L0Audit.SpecManifestVerified, cat.L0Audit.SpecManifestDigest)
	fmt.Fprintf(&b, "- **Historical Archive (`lab/resilience/world/historical/testdata/MANIFEST.json`):** sha256=`%s`, files=`%d`\n", cat.L0Audit.HistoricalManifestSHA256, cat.L0Audit.HistoricalFileCount)
	fmt.Fprintf(&b, "- **AST Blinding (`sealed.CheckDir`):** violations=`%d`, passed=`%v`\n", cat.L0Audit.ASTViolations, cat.L0Audit.ASTBlindingPassed)
	fmt.Fprintf(&b, "- **Go + Fari Purity:** `.py` files=`%d`, global `math/rand` files=`%d`\n", cat.L0Audit.PythonFilesFound, cat.L0Audit.GlobalMathRandFilesFound)
	fmt.Fprintf(&b, "- **SHA256SUMS Verification:** manifests=`%d`, entries=`%d`, hashed=`%d`, stat-skipped=`%d` (`%s`), failures=`%d`\n",
		cat.L0Audit.SHA256ManifestsChecked, cat.L0Audit.SHA256EntriesTotal, cat.L0Audit.SHA256FilesHashed,
		cat.L0Audit.SHA256FilesStatSkipped, strings.Join(cat.L0Audit.SHA256SkippedPaths, ", "), len(cat.L0Audit.SHA256Failures))
	fmt.Fprintf(&b, "- **Negative Retention & Mode Guardrail:** retained=`%d` (complete=`%v`), mode_guardrail=`%v` (unrun live claims=`%d`)\n\n",
		cat.L0Audit.NegativeResultsRetained, cat.L0Audit.NegativeRetentionComplete, cat.L0Audit.ModeLabelGuardrailPassed, len(cat.L0Audit.UnrunLiveClaimsDetected))

	b.WriteString("### ExecutionMode & OutcomeKind Distribution\n\n")
	b.WriteString("| Dimension | Breakdown |\n|---|---|\n")
	fmt.Fprintf(&b, "| `ExecutionMode` | %s |\n", formatCountMap(cat.L0Audit.ModeCounts))
	fmt.Fprintf(&b, "| `OutcomeKind` | %s |\n\n", formatCountMap(cat.L0Audit.OutcomeCounts))

	b.WriteString("## 4. Complete Evidence Outcomes (Wins & Verbatim Negative/Inconclusive/Counterexample Retention)\n\n")
	b.WriteString("| Outcome ID | Kind | Mode | Phase | Preserved | Summary | Source |\n")
	b.WriteString("|---|---|---|---|:---:|---|---|\n")
	for _, o := range cat.Outcomes {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` | %v | %s | `%s` (`%s`) |\n",
			o.ID, o.Kind, o.ExecutionMode, o.RunPhase, o.PreservationRequired, o.Summary, o.SourcePath, shortDigest(o.SourceDigest))
	}
	b.WriteByte('\n')

	b.WriteString("## 5. Retained Track Defect & Environment Failure Traces\n\n")
	b.WriteString("| Trace ID | Package | Gen | Kind | Mode | Status | Symptom | Resolution |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	for _, ft := range cat.FailureTraces {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | %s | %s |\n",
			ft.ID, ft.PackageID, ft.Generation, ft.Kind, ft.ExecutionMode, ft.Status, ft.Symptom, ft.Resolution)
	}
	b.WriteByte('\n')

	b.WriteString("## 6. Conditional Ship / Hold / Rollback Synthesis (6 Target Environments)\n\n")
	for _, rec := range cat.Recommendations {
		fmt.Fprintf(&b, "### `%s` — `%s`\n\n", rec.Environment, rec.Status)
		fmt.Fprintf(&b, "- **Least-Cost Choice:** %s\n", rec.LeastCostChoice)
		fmt.Fprintf(&b, "- **Rationale:** %s\n", rec.Rationale)
		if rec.CostEnvelope != "" {
			fmt.Fprintf(&b, "- **Cost Envelope:** %s\n", rec.CostEnvelope)
		}
		fmt.Fprintf(&b, "- **Supporting Receipts:** `%s`\n", strings.Join(rec.SupportingReceiptIDs, "`, `"))
		if len(rec.BlockingEvidenceIDs) > 0 {
			fmt.Fprintf(&b, "- **Blocking / Cautionary Evidence:** `%s`\n", strings.Join(rec.BlockingEvidenceIDs, "`, `"))
		}
		b.WriteString("- **Activation Conditions:**\n")
		for _, cond := range rec.ActivationConditions {
			fmt.Fprintf(&b, "  - %s\n", cond)
		}
		b.WriteString("- **Failure Fallbacks:**\n")
		for _, fb := range rec.FailureFallbacks {
			fmt.Fprintf(&b, "  - %s\n", fb)
		}
		fmt.Fprintf(&b, "- **Rollback Pin:** `%s`\n\n", rec.RollbackPin)
	}

	return []byte(b.String()), nil
}

// WriteResults writes evidence_catalog.json, report.md, and SHA256SUMS into outDir.
func WriteResults(outDir string, cat *EvidenceCatalog) error {
	if cat == nil {
		return fmt.Errorf("%w: nil catalog", ErrInvalidCatalog)
	}
	jsonBytes, err := MarshalCatalogJSON(cat)
	if err != nil {
		return err
	}
	mdBytes, err := RenderMarkdownReport(cat)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	files := map[string][]byte{
		"evidence_catalog.json": jsonBytes,
		"report.md":             mdBytes,
	}
	names := make([]string, 0, len(files))
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			return err
		}
		names = append(names, name)
	}
	slices.Sort(names)

	var sums strings.Builder
	for _, name := range names {
		fmt.Fprintf(&sums, "%s  %s\n", spec.SHA256Hex(files[name]), name)
	}
	return os.WriteFile(filepath.Join(outDir, "SHA256SUMS"), []byte(sums.String()), 0o644)
}

func formatCountMap(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("`%s`=%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func shortDigest(d string) string {
	trimmed := strings.TrimPrefix(d, "sha256:")
	if len(trimmed) > 12 {
		return trimmed[:12]
	}
	return trimmed
}
