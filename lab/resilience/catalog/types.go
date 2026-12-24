// Package catalog synthesizes the Pkg 13 verified resilience evidence catalog
// and per-environment conditional ship/hold/rollback synthesis across Catena
// repositories (pgwire, cogitamus Pkg 00-12, nectere Pkg 06/09/11 + Eventumd
// Phase 0, and memoria Pkg 10).
//
// It relies solely on the Go standard library plus lab/resilience/spec and
// lab/resilience/sealed, never executes unrun live LLM claims, and enforces
// negative-result preservation and L0 AST/SHA-256 invariants on disk.
package catalog

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// CatalogSchema pins the canonical JSON schema for Pkg 13 evidence catalogs.
	CatalogSchema = "resilience-evidence-catalog-v1"

	// ContractVersion pins the frozen resilience contract version.
	ContractVersion = spec.ContractVersion

	// DefaultFastHashCapBytes is an optional cap (64 MiB) callers may pass via
	// BuildOptions.MaxFastHashBytes to stat-verify 445 MiB screen113.json in fast loops.
	// Zero or negative MaxFastHashBytes hashes every file in full.
	DefaultFastHashCapBytes int64 = 64 * 1024 * 1024
)

var (
	// ErrInvalidCatalog reports a schema, contract, or structural validation failure.
	ErrInvalidCatalog = errors.New("catalog: invalid evidence catalog")

	// ErrAuditFailed reports an L0 invariant violation (AST blinding, Python
	// presence, global math/rand, SHA256SUMS mismatch, mode-label violation, or
	// missing negative/inconclusive preservation).
	ErrAuditFailed = errors.New("catalog: L0 invariant audit failed")

	// ErrDigestMismatch reports a digest mismatch between an evidence catalog
	// and its canonical SHA-256 commitment.
	ErrDigestMismatch = errors.New("catalog: digest mismatch")
)

// OutcomeKind classifies an evaluated outcome entry without omitting negative
// or blocked findings.
type OutcomeKind string

const (
	OutcomeWin          OutcomeKind = "win"
	OutcomeHarm         OutcomeKind = "harm"
	OutcomeTie          OutcomeKind = "tie"
	OutcomeInconclusive OutcomeKind = "inconclusive"
	OutcomeFailureTrace OutcomeKind = "failure_trace"
)

// Valid reports whether k is one of the five closed OutcomeKind values.
func (k OutcomeKind) Valid() bool {
	switch k {
	case OutcomeWin, OutcomeHarm, OutcomeTie, OutcomeInconclusive, OutcomeFailureTrace:
		return true
	default:
		return false
	}
}

// ExecutionMode strictly identifies how evidence was generated or verified.
type ExecutionMode string

const (
	ExecSynthetic           ExecutionMode = "synthetic"
	ExecArchivedFixture     ExecutionMode = "archived-fixture"
	ExecDeterministicReader ExecutionMode = "deterministic-reader"
	ExecCounterfactualRep   ExecutionMode = "counterfactual-replay"
	ExecProcessFault        ExecutionMode = "process-fault"
	ExecLiveBlocked         ExecutionMode = "live-blocked"
)

// Valid reports whether m is one of the six closed ExecutionMode values.
func (m ExecutionMode) Valid() bool {
	switch m {
	case ExecSynthetic,
		ExecArchivedFixture,
		ExecDeterministicReader,
		ExecCounterfactualRep,
		ExecProcessFault,
		ExecLiveBlocked:
		return true
	default:
		return false
	}
}

// RepoPin records a verified repository revision and module dependency surface.
type RepoPin struct {
	Repo                     string   `json:"repo"`
	ShortName                string   `json:"short_name"`
	Commit                   string   `json:"commit"`
	GoListModules            []string `json:"go_list_modules"`
	DirectExternalRequires   []string `json:"direct_external_requires,omitempty"`
	IndirectExternalRequires []string `json:"indirect_external_requires,omitempty"`
	ExternalDepCount         int      `json:"external_dep_count"`
	ResilienceAddedDepCount  int      `json:"resilience_added_dep_count"`
	HasGoSum                 bool     `json:"has_go_sum"`
	PackagesCovered          []string `json:"packages_covered"`
	Notes                    string   `json:"notes,omitempty"`
}

// Validate checks RepoPin identifiers and non-empty commit/module fields.
func (r RepoPin) Validate() error {
	if strings.TrimSpace(r.Repo) == "" || strings.TrimSpace(r.ShortName) == "" {
		return fmt.Errorf("%w: repo pin missing repo or short_name", ErrInvalidCatalog)
	}
	if !isHexDigest40(r.Commit) {
		return fmt.Errorf("%w: repo pin %q has invalid 40-hex commit %q", ErrInvalidCatalog, r.ShortName, r.Commit)
	}
	if len(r.GoListModules) == 0 || len(r.PackagesCovered) == 0 {
		return fmt.Errorf("%w: repo pin %q missing go_list_modules or packages_covered", ErrInvalidCatalog, r.ShortName)
	}
	if r.ExternalDepCount < 0 || r.ResilienceAddedDepCount < 0 {
		return fmt.Errorf("%w: repo pin %q has negative dep count ext=%d added=%d", ErrInvalidCatalog, r.ShortName, r.ExternalDepCount, r.ResilienceAddedDepCount)
	}
	if len(r.DirectExternalRequires)+len(r.IndirectExternalRequires) > 0 && r.ExternalDepCount != len(r.DirectExternalRequires)+len(r.IndirectExternalRequires) {
		return fmt.Errorf("%w: repo pin %q external_dep_count=%d != direct(%d)+indirect(%d)", ErrInvalidCatalog, r.ShortName, r.ExternalDepCount, len(r.DirectExternalRequires), len(r.IndirectExternalRequires))
	}
	return nil
}

// ArtifactDigest records a verified primary file digest or canonical report digest.
type ArtifactDigest struct {
	Path            string `json:"path"`
	SHA256          string `json:"sha256"`
	CanonicalDigest string `json:"canonical_digest,omitempty"`
	ManifestPath    string `json:"manifest_path,omitempty"`
	SizeBytes       int64  `json:"size_bytes"`
	Hashed          bool   `json:"hashed"`
}

// Validate verifies ArtifactDigest fields and SHA-256 formatting.
func (a ArtifactDigest) Validate() error {
	if strings.TrimSpace(a.Path) == "" {
		return fmt.Errorf("%w: artifact digest missing path", ErrInvalidCatalog)
	}
	if !spec.IsValidSHA256(a.SHA256) {
		return fmt.Errorf("%w: artifact %q has invalid sha256 %q", ErrInvalidCatalog, a.Path, a.SHA256)
	}
	if a.CanonicalDigest != "" && !spec.IsValidSHA256(a.CanonicalDigest) {
		return fmt.Errorf("%w: artifact %q has invalid canonical_digest %q", ErrInvalidCatalog, a.Path, a.CanonicalDigest)
	}
	if a.SizeBytes < 0 {
		return fmt.Errorf("%w: artifact %q has negative size_bytes %d", ErrInvalidCatalog, a.Path, a.SizeBytes)
	}
	return nil
}

// PackageReceipt records verified execution, test, and cryptographic report receipts
// for one repository package track.
type PackageReceipt struct {
	ID                string             `json:"id"`
	Track             string             `json:"track"`
	Repo              string             `json:"repo"`
	Commit            string             `json:"commit"`
	ChildSwarmID      string             `json:"child_swarm_id"`
	ReportDigest      string             `json:"report_digest"`
	PackagesPassed    int                `json:"packages_passed"`
	RaceTestCommand   string             `json:"race_test_command"`
	ExecutionModes    []ExecutionMode    `json:"execution_modes"`
	PrimarySources    []string           `json:"primary_sources"`
	ArtifactDigests   []ArtifactDigest   `json:"artifact_digests,omitempty"`
	Metrics           map[string]float64 `json:"metrics,omitempty"`
	Attributes        map[string]string  `json:"attributes,omitempty"`
	Invariants        []string           `json:"invariants,omitempty"`
	VerificationScope string             `json:"verification_scope"`
}

// Validate checks PackageReceipt invariants and closed ExecutionMode labels.
func (p PackageReceipt) Validate() error {
	if !spec.IsValidID(p.ID) || strings.TrimSpace(p.Track) == "" || strings.TrimSpace(p.Repo) == "" {
		return fmt.Errorf("%w: package receipt %q missing required identity fields", ErrInvalidCatalog, p.ID)
	}
	if !isHexDigest40(p.Commit) {
		return fmt.Errorf("%w: package receipt %q has invalid commit %q", ErrInvalidCatalog, p.ID, p.Commit)
	}
	if !isValidPrefixedSHA256(p.ReportDigest) {
		return fmt.Errorf("%w: package receipt %q has invalid report_digest %q", ErrInvalidCatalog, p.ID, p.ReportDigest)
	}
	if p.PackagesPassed <= 0 || strings.TrimSpace(p.RaceTestCommand) == "" {
		return fmt.Errorf("%w: package receipt %q missing passing package test receipt", ErrInvalidCatalog, p.ID)
	}
	if len(p.ExecutionModes) == 0 {
		return fmt.Errorf("%w: package receipt %q has empty execution_modes", ErrInvalidCatalog, p.ID)
	}
	for _, m := range p.ExecutionModes {
		if !m.Valid() {
			return fmt.Errorf("%w: package receipt %q has invalid execution_mode %q", ErrInvalidCatalog, p.ID, m)
		}
	}
	for _, a := range p.ArtifactDigests {
		if err := a.Validate(); err != nil {
			return err
		}
	}
	for k, v := range p.Metrics {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: package receipt %q metric %q is non-finite", ErrInvalidCatalog, p.ID, k)
		}
	}
	return nil
}

// OutcomeEntry captures one experimental result, negative finding, tie,
// inconclusive bound, counterexample, or failure trace under an explicit mode.
type OutcomeEntry struct {
	ID                   string             `json:"id"`
	PackageID            string             `json:"package_id"`
	Track                string             `json:"track"`
	Experiment           string             `json:"experiment"`
	Kind                 OutcomeKind        `json:"kind"`
	ExecutionMode        ExecutionMode      `json:"execution_mode"`
	RunPhase             string             `json:"run_phase"`
	Title                string             `json:"title"`
	Summary              string             `json:"summary"`
	Metrics              map[string]float64 `json:"metrics,omitempty"`
	Flags                map[string]bool    `json:"flags,omitempty"`
	Attributes           map[string]string  `json:"attributes,omitempty"`
	SourcePath           string             `json:"source_path"`
	SourceDigest         string             `json:"source_digest"`
	PreservationRequired bool               `json:"preservation_required"`
}

// Validate enforces closed Kind/ExecutionMode enums and finite metrics.
func (o OutcomeEntry) Validate() error {
	if !spec.IsValidID(o.ID) || !spec.IsValidID(o.PackageID) {
		return fmt.Errorf("%w: outcome %q has invalid id or package_id", ErrInvalidCatalog, o.ID)
	}
	if !o.Kind.Valid() {
		return fmt.Errorf("%w: outcome %q has invalid kind %q", ErrInvalidCatalog, o.ID, o.Kind)
	}
	if !o.ExecutionMode.Valid() {
		return fmt.Errorf("%w: outcome %q has invalid execution_mode %q", ErrInvalidCatalog, o.ID, o.ExecutionMode)
	}
	if strings.TrimSpace(o.Title) == "" || strings.TrimSpace(o.Summary) == "" || strings.TrimSpace(o.SourcePath) == "" {
		return fmt.Errorf("%w: outcome %q missing title, summary, or source_path", ErrInvalidCatalog, o.ID)
	}
	if !isValidPrefixedOrRawSHA256(o.SourceDigest) {
		return fmt.Errorf("%w: outcome %q has invalid source_digest %q", ErrInvalidCatalog, o.ID, o.SourceDigest)
	}
	for k, v := range o.Metrics {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: outcome %q metric %q is non-finite", ErrInvalidCatalog, o.ID, k)
		}
	}
	return nil
}

// FailureTrace records a retained defect, environment block, baseline test
// exception, concurrent edit conflict, or falsifying counterexample.
type FailureTrace struct {
	ID               string        `json:"id"`
	PackageID        string        `json:"package_id"`
	Repo             string        `json:"repo"`
	Commit           string        `json:"commit"`
	ChildSwarmID     string        `json:"child_swarm_id,omitempty"`
	Generation       string        `json:"generation"`
	Kind             string        `json:"kind"`
	ExecutionMode    ExecutionMode `json:"execution_mode"`
	Symptom          string        `json:"symptom"`
	RootCause        string        `json:"root_cause"`
	Resolution       string        `json:"resolution"`
	ResolvedInCommit string        `json:"resolved_in_commit,omitempty"`
	Status           string        `json:"status"`
}

// Validate checks FailureTrace identifiers and closed ExecutionMode.
func (f FailureTrace) Validate() error {
	if !spec.IsValidID(f.ID) || !spec.IsValidID(f.PackageID) {
		return fmt.Errorf("%w: failure trace %q has invalid id or package_id", ErrInvalidCatalog, f.ID)
	}
	if !f.ExecutionMode.Valid() {
		return fmt.Errorf("%w: failure trace %q has invalid execution_mode %q", ErrInvalidCatalog, f.ID, f.ExecutionMode)
	}
	if strings.TrimSpace(f.Symptom) == "" || strings.TrimSpace(f.RootCause) == "" || strings.TrimSpace(f.Resolution) == "" {
		return fmt.Errorf("%w: failure trace %q missing symptom, root_cause, or resolution", ErrInvalidCatalog, f.ID)
	}
	if f.ResolvedInCommit != "" && !isHexDigest40(f.ResolvedInCommit) {
		return fmt.Errorf("%w: failure trace %q invalid resolved_in_commit %q", ErrInvalidCatalog, f.ID, f.ResolvedInCommit)
	}
	return nil
}

// L0InvariantAudit captures the on-disk verification results across AST
// import blinding, zero Python, zero global math/rand, SHA256SUMS integrity,
// negative-result preservation, and execution-mode label guardrails.
type L0InvariantAudit struct {
	ResilienceRoot            string         `json:"resilience_root"`
	CrossRepoResilienceTrees  []string       `json:"cross_repo_resilience_trees,omitempty"`
	ASTBlindingPassed         bool           `json:"ast_blinding_passed"`
	ASTViolations             int            `json:"ast_violations"`
	ASTViolationDetails       []string       `json:"ast_violation_details,omitempty"`
	PythonFilesFound          int            `json:"python_files_found"`
	PythonFiles               []string       `json:"python_files,omitempty"`
	GlobalMathRandFilesFound  int            `json:"global_math_rand_files_found"`
	GlobalMathRandFiles       []string       `json:"global_math_rand_files,omitempty"`
	SHA256ManifestsChecked    int            `json:"sha256_manifests_checked"`
	SHA256EntriesTotal        int            `json:"sha256_entries_total"`
	SHA256FilesHashed         int            `json:"sha256_files_hashed"`
	SHA256FilesStatSkipped    int            `json:"sha256_files_stat_skipped"`
	SHA256SkippedPaths        []string       `json:"sha256_skipped_paths,omitempty"`
	SHA256Failures            []string       `json:"sha256_failures,omitempty"`
	SpecManifestVerified      bool           `json:"spec_manifest_verified"`
	SpecManifestDigest        string         `json:"spec_manifest_digest"`
	HistoricalManifestSHA256  string         `json:"historical_manifest_sha256"`
	HistoricalFileCount       int            `json:"historical_file_count"`
	NegativeResultsRetained   int            `json:"negative_results_retained"`
	NegativeRetentionComplete bool           `json:"negative_retention_complete"`
	MissingNegativeIDs        []string       `json:"missing_negative_ids,omitempty"`
	ModeLabelGuardrailPassed  bool           `json:"mode_label_guardrail_passed"`
	UnrunLiveClaimsDetected   []string       `json:"unrun_live_claims_detected,omitempty"`
	ModeCounts                map[string]int `json:"mode_counts"`
	OutcomeCounts             map[string]int `json:"outcome_counts"`
	Passed                    bool           `json:"passed"`
}

// EnvironmentRecommendation synthesizes conditional ship/hold/rollback policy
// for one target deployment environment.
type EnvironmentRecommendation struct {
	Environment          string   `json:"environment"`
	Status               string   `json:"status"`
	LeastCostChoice      string   `json:"least_cost_choice"`
	Rationale            string   `json:"rationale"`
	SupportingReceiptIDs []string `json:"supporting_receipt_ids"`
	BlockingEvidenceIDs  []string `json:"blocking_evidence_ids,omitempty"`
	ActivationConditions []string `json:"activation_conditions"`
	FailureFallbacks     []string `json:"failure_fallbacks"`
	RollbackPin          string   `json:"rollback_pin"`
	CostEnvelope         string   `json:"cost_envelope,omitempty"`
}

// Validate checks that every recommendation supplies a least-cost choice,
// activation conditions, failure fallbacks, and a rollback pin.
func (r EnvironmentRecommendation) Validate() error {
	if !spec.IsValidID(r.Environment) || strings.TrimSpace(r.Status) == "" {
		return fmt.Errorf("%w: recommendation %q missing environment or status", ErrInvalidCatalog, r.Environment)
	}
	if strings.TrimSpace(r.LeastCostChoice) == "" || strings.TrimSpace(r.RollbackPin) == "" {
		return fmt.Errorf("%w: recommendation %q missing least_cost_choice or rollback_pin", ErrInvalidCatalog, r.Environment)
	}
	if len(r.ActivationConditions) == 0 || len(r.FailureFallbacks) == 0 || len(r.SupportingReceiptIDs) == 0 {
		return fmt.Errorf("%w: recommendation %q missing activation_conditions, failure_fallbacks, or supporting_receipt_ids", ErrInvalidCatalog, r.Environment)
	}
	return nil
}

// EvidenceCatalog is the top-level schema for Cogitamus Pkg 13 synthesis.
type EvidenceCatalog struct {
	Schema          string                      `json:"schema"`
	ContractVersion string                      `json:"contract_version"`
	Title           string                      `json:"title"`
	BaseRevision    string                      `json:"base_revision"`
	RepoPins        []RepoPin                   `json:"repo_pins"`
	PackageReceipts []PackageReceipt            `json:"package_receipts"`
	Outcomes        []OutcomeEntry              `json:"outcomes"`
	FailureTraces   []FailureTrace              `json:"failure_traces"`
	L0Audit         L0InvariantAudit            `json:"l0_audit"`
	Recommendations []EnvironmentRecommendation `json:"recommendations"`
	CatalogDigest   string                      `json:"catalog_digest,omitempty"`
}

// Validate verifies structural validity across the entire EvidenceCatalog.
func (c EvidenceCatalog) Validate() error {
	if c.Schema != CatalogSchema {
		return fmt.Errorf("%w: unexpected schema %q != %q", ErrInvalidCatalog, c.Schema, CatalogSchema)
	}
	if c.ContractVersion != ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q != %q", ErrInvalidCatalog, c.ContractVersion, ContractVersion)
	}
	if !isHexDigest40(c.BaseRevision) {
		return fmt.Errorf("%w: invalid base_revision %q", ErrInvalidCatalog, c.BaseRevision)
	}
	if len(c.RepoPins) == 0 || len(c.PackageReceipts) == 0 || len(c.Outcomes) == 0 || len(c.Recommendations) == 0 {
		return fmt.Errorf("%w: catalog sections must be non-empty", ErrInvalidCatalog)
	}
	for _, rp := range c.RepoPins {
		if err := rp.Validate(); err != nil {
			return err
		}
	}
	receiptSet := make(map[string]struct{}, len(c.PackageReceipts))
	for _, pr := range c.PackageReceipts {
		if err := pr.Validate(); err != nil {
			return err
		}
		if _, dup := receiptSet[pr.ID]; dup {
			return fmt.Errorf("%w: duplicate package_receipt id %q", ErrInvalidCatalog, pr.ID)
		}
		receiptSet[pr.ID] = struct{}{}
	}
	outcomeSet := make(map[string]struct{}, len(c.Outcomes))
	for _, out := range c.Outcomes {
		if err := out.Validate(); err != nil {
			return err
		}
		if _, ok := receiptSet[out.PackageID]; !ok {
			return fmt.Errorf("%w: outcome %q references unknown package_id %q", ErrInvalidCatalog, out.ID, out.PackageID)
		}
		if _, dup := outcomeSet[out.ID]; dup {
			return fmt.Errorf("%w: duplicate outcome id %q", ErrInvalidCatalog, out.ID)
		}
		outcomeSet[out.ID] = struct{}{}
	}
	traceSet := make(map[string]struct{}, len(c.FailureTraces))
	for _, tr := range c.FailureTraces {
		if err := tr.Validate(); err != nil {
			return err
		}
		if _, ok := receiptSet[tr.PackageID]; !ok {
			return fmt.Errorf("%w: failure_trace %q references unknown package_id %q", ErrInvalidCatalog, tr.ID, tr.PackageID)
		}
		if _, dup := traceSet[tr.ID]; dup {
			return fmt.Errorf("%w: duplicate failure_trace id %q", ErrInvalidCatalog, tr.ID)
		}
		traceSet[tr.ID] = struct{}{}
	}
	for _, rec := range c.Recommendations {
		if err := rec.Validate(); err != nil {
			return err
		}
		for _, sid := range rec.SupportingReceiptIDs {
			if _, ok := receiptSet[sid]; !ok {
				return fmt.Errorf("%w: recommendation %q references unknown receipt %q", ErrInvalidCatalog, rec.Environment, sid)
			}
		}
		for _, bid := range rec.BlockingEvidenceIDs {
			_, inOut := outcomeSet[bid]
			_, inTr := traceSet[bid]
			if !inOut && !inTr {
				return fmt.Errorf("%w: recommendation %q references unknown blocking evidence %q", ErrInvalidCatalog, rec.Environment, bid)
			}
		}
	}
	if c.CatalogDigest != "" && !spec.IsValidSHA256(c.CatalogDigest) {
		return fmt.Errorf("%w: invalid catalog_digest %q", ErrInvalidCatalog, c.CatalogDigest)
	}
	return nil
}

// ComputeDigest returns the canonical SHA-256 hex digest of c with
// CatalogDigest cleared so callers can verify integrity independently.
func (c EvidenceCatalog) ComputeDigest() (string, error) {
	cp := c.normalized()
	cp.CatalogDigest = ""
	return spec.CanonicalDigest(cp)
}

// VerifyDigest checks that c validates, has a non-empty CatalogDigest, and
// matches ComputeDigest().
func (c EvidenceCatalog) VerifyDigest() error {
	if err := c.Validate(); err != nil {
		return err
	}
	if !spec.IsValidSHA256(c.CatalogDigest) {
		return fmt.Errorf("%w: missing or invalid catalog_digest", ErrDigestMismatch)
	}
	got, err := c.ComputeDigest()
	if err != nil {
		return err
	}
	if got != c.CatalogDigest {
		return fmt.Errorf("%w: digest %s != recorded %s", ErrDigestMismatch, got, c.CatalogDigest)
	}
	return nil
}

func (c EvidenceCatalog) normalized() EvidenceCatalog {
	cp := c
	if cp.RepoPins != nil {
		cp.RepoPins = slices.Clone(c.RepoPins)
	}
	if cp.PackageReceipts != nil {
		cp.PackageReceipts = slices.Clone(c.PackageReceipts)
	}
	if cp.Outcomes != nil {
		cp.Outcomes = slices.Clone(c.Outcomes)
	}
	if cp.FailureTraces != nil {
		cp.FailureTraces = slices.Clone(c.FailureTraces)
	}
	if cp.Recommendations != nil {
		cp.Recommendations = slices.Clone(c.Recommendations)
	}
	return cp
}

// ResolveRepoRoot locates the repository root containing go.mod and
// lab/resilience/spec/manifest.json, searching upward from explicit, cwd,
// and the source file path.
func ResolveRepoRoot(explicit string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		if hasRepoLayout(abs) {
			return abs, nil
		}
		return "", fmt.Errorf("%w: %q does not contain go.mod and lab/resilience/spec/manifest.json", ErrInvalidCatalog, explicit)
	}
	if wd, err := os.Getwd(); err == nil {
		if root, ok := searchUpwardForRepo(wd); ok {
			return root, nil
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, ok := searchUpwardForRepo(filepath.Dir(file)); ok {
			return root, nil
		}
	}
	return "", fmt.Errorf("%w: unable to locate cogitamus repository root", ErrInvalidCatalog)
}

func searchUpwardForRepo(start string) (string, bool) {
	dir := start
	for {
		if hasRepoLayout(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func hasRepoLayout(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil || st.IsDir() {
		return false
	}
	if st, err := os.Stat(filepath.Join(dir, "lab", "resilience", "spec", "manifest.json")); err != nil || st.IsDir() {
		return false
	}
	return true
}

func isHexDigest40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isValidPrefixedSHA256(s string) bool {
	if !strings.HasPrefix(s, "sha256:") {
		return false
	}
	return spec.IsValidSHA256(strings.TrimPrefix(s, "sha256:"))
}

func isValidPrefixedOrRawSHA256(s string) bool {
	if strings.HasPrefix(s, "sha256:") {
		return spec.IsValidSHA256(strings.TrimPrefix(s, "sha256:"))
	}
	return spec.IsValidSHA256(s)
}

func cleanFloat(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}
