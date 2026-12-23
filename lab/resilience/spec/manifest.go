package spec

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
)

const (
	ManifestSchema            = "resilience-manifest-v1"
	HistoricalManifestSchema  = "resilience-historical-manifest-v1"
	HistoricalManifestPath    = "lab/resilience/world/historical/testdata/MANIFEST.json"
	HistoricalManifestSHA256  = "fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4"
	HistoricalFileCount       = 116
	HistoricalNectereRev      = "71fd71f002fd8cc89ae3ff1b34bd14685baa98ca"
	HistoricalMemoriaRev      = "176e181f2d20395505c665d6825602545fd80859"
	CogitamusBaseRev          = "4a4c4a7aab8d8a06e057187269287ca8ede66d28"
	CogitamusHistoricalCommit = "48a691ca4e38980784370645ff6dd8e8dbe69473"
	SpecManifestRelPath       = "lab/resilience/spec/manifest.json"

	maxHistoricalManifestBytes = 256 * 1024
)

//go:embed manifest.json
var embeddedManifestJSON []byte

// SourcePin records a pinned upstream repository revision and path prefix.
type SourcePin struct {
	Repo   string `json:"repo"`
	Rev    string `json:"rev"`
	Prefix string `json:"prefix"`
}

// HistoricalPin pins the checked-in historical camera/scene testdata manifest.
type HistoricalPin struct {
	Schema         string      `json:"schema"`
	Commit         string      `json:"commit"`
	ManifestPath   string      `json:"manifest_path"`
	ManifestSHA256 string      `json:"manifest_sha256"`
	FileCount      int         `json:"file_count"`
	Sources        []SourcePin `json:"sources"`
}

// HostIntegrationPin documents the Nectere v1 (cogitamus) vs v2 (root host) boundary.
type HostIntegrationPin struct {
	CogitamusNectereDep string `json:"cogitamus_nectere_dep"`
	RootHostBoundary    string `json:"root_host_boundary"`
	RecallCompatible    bool   `json:"recall_compatible"`
}

// ContractSchemas pins the logical contract schema names for resilience-v1.
type ContractSchemas struct {
	RunPlan         string `json:"run_plan"`
	Observation     string `json:"observation"`
	Estimate        string `json:"estimate"`
	Challenge       string `json:"challenge"`
	ViewAnswer      string `json:"view_answer"`
	Receipt         string `json:"receipt"`
	Resolution      string `json:"resolution"`
	PracticeOutcome string `json:"practice_outcome"`
}

// ModelIdentity records a pinned baseline model name, family, and role.
type ModelIdentity struct {
	Name   string `json:"name"`
	Family string `json:"family"`
	Role   string `json:"role"`
}

// SplitRule records dataset split ownership and learning eligibility.
type SplitRule struct {
	Split                 WorldSplit `json:"split"`
	Owner                 string     `json:"owner"`
	LearningEligible      bool       `json:"learning_eligible"`
	SealedUntilEvaluation bool       `json:"sealed_until_evaluation"`
}

// VerificationBoundary pins isolation invariants enforced across Pkg 00-04.
type VerificationBoundary struct {
	ChallengeNoGrants               bool       `json:"challenge_no_grants"`
	ChallengeNoSelfOriginCount      bool       `json:"challenge_no_self_origin_count"`
	ViewAnswerNoWorkerIDs           bool       `json:"view_answer_no_worker_ids"`
	ViewAnswerNoAnswerKey           bool       `json:"view_answer_no_answer_key"`
	ViewAnswerNoFaultLabels         bool       `json:"view_answer_no_fault_labels"`
	ResolutionEvaluatorOnly         bool       `json:"resolution_evaluator_only"`
	PracticeOutcomeSplit            WorldSplit `json:"practice_outcome_split"`
	PracticeOutcomeRequiresVerified bool       `json:"practice_outcome_requires_verified"`
}

// Manifest is the pinned configuration and provenance manifest for resilience-v1.
type Manifest struct {
	Schema               string               `json:"schema"`
	ContractVersion      string               `json:"contract_version"`
	BaseRevision         string               `json:"base_revision"`
	Historical           HistoricalPin        `json:"historical"`
	HostIntegration      HostIntegrationPin   `json:"host_integration"`
	Schemas              ContractSchemas      `json:"schemas"`
	Models               []ModelIdentity      `json:"models"`
	SplitOwnership       []SplitRule          `json:"split_ownership"`
	EventOrder           []string             `json:"event_order"`
	LogicalTimeUnit      string               `json:"logical_time_unit"`
	WallTimeUnit         string               `json:"wall_time_unit"`
	Budgets              BudgetLimits         `json:"budgets"`
	VerificationBoundary VerificationBoundary `json:"verification_boundary"`
}

// DefaultManifest returns the frozen manifest for contract version resilience-v1.
func DefaultManifest() Manifest {
	return Manifest{
		Schema:          ManifestSchema,
		ContractVersion: ContractVersion,
		BaseRevision:    CogitamusBaseRev,
		Historical: HistoricalPin{
			Schema:         HistoricalManifestSchema,
			Commit:         CogitamusHistoricalCommit,
			ManifestPath:   HistoricalManifestPath,
			ManifestSHA256: HistoricalManifestSHA256,
			FileCount:      HistoricalFileCount,
			Sources: []SourcePin{
				{Repo: "nectere", Rev: HistoricalNectereRev, Prefix: "cmd/nectere-live"},
				{Repo: "memoria", Rev: HistoricalMemoriaRev, Prefix: "scene"},
			},
		},
		HostIntegration: HostIntegrationPin{
			CogitamusNectereDep: "github.com/WillBeebe/nectere@v1.20.2",
			RootHostBoundary:    "fixture-exchange-v1-v2-isolated-host",
			RecallCompatible:    true,
		},
		Schemas: ContractSchemas{
			RunPlan:         RunPlanSchema,
			Observation:     "resilience-observation-v1",
			Estimate:        "resilience-estimate-v1",
			Challenge:       "resilience-challenge-v1",
			ViewAnswer:      "resilience-view-answer-v1",
			Receipt:         ReceiptSchema,
			Resolution:      ResolutionSchema,
			PracticeOutcome: PracticeOutcomeSchema,
		},
		Models: []ModelIdentity{
			{Name: "qwen3-vl:2b-instruct", Family: "qwen3-vl", Role: "baseline-observer-and-fresh-reader"},
			{Name: "gpt-6-luna", Family: "gpt-6", Role: "alternate-observer-and-comparison-reader"},
			{Name: "deterministic-reference", Family: "deterministic", Role: "offline-controls-and-resolver"},
		},
		SplitOwnership: []SplitRule{
			{Split: SplitDevelopment, Owner: "historical-archive-only", LearningEligible: false, SealedUntilEvaluation: false},
			{Split: SplitPractice, Owner: "practice-coordinator", LearningEligible: true, SealedUntilEvaluation: false},
			{Split: SplitSelection, Owner: "independent-evaluator", LearningEligible: false, SealedUntilEvaluation: true},
			{Split: SplitConfirmation, Owner: "independent-evaluator", LearningEligible: false, SealedUntilEvaluation: true},
			{Split: SplitReplication, Owner: "independent-replication-team", LearningEligible: false, SealedUntilEvaluation: true},
		},
		EventOrder:      DefaultEventOrder(),
		LogicalTimeUnit: "tick",
		WallTimeUnit:    "ms",
		Budgets:         DefaultBudgets(),
		VerificationBoundary: VerificationBoundary{
			ChallengeNoGrants:               true,
			ChallengeNoSelfOriginCount:      true,
			ViewAnswerNoWorkerIDs:           true,
			ViewAnswerNoAnswerKey:           true,
			ViewAnswerNoFaultLabels:         true,
			ResolutionEvaluatorOnly:         true,
			PracticeOutcomeSplit:            SplitPractice,
			PracticeOutcomeRequiresVerified: true,
		},
	}
}

func (m Manifest) normalized() Manifest {
	cp := m
	cp.Historical.Sources = nonNilSlice(m.Historical.Sources)
	cp.Models = nonNilSlice(m.Models)
	cp.SplitOwnership = nonNilSlice(m.SplitOwnership)
	cp.EventOrder = nonNilSlice(m.EventOrder)
	return cp
}

func (m Manifest) normalizedAny() any { return m.normalized() }

// Validate checks internal structural validity of Manifest.
func (m Manifest) Validate() error {
	if m.Schema != ManifestSchema {
		return fmt.Errorf("%w: unexpected manifest schema %q", ErrManifestMismatch, m.Schema)
	}
	if m.ContractVersion != ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q", ErrManifestMismatch, m.ContractVersion)
	}
	if !IsValidID(m.BaseRevision) {
		return fmt.Errorf("%w: invalid base_revision", ErrInvalidID)
	}
	if m.Historical.Schema != HistoricalManifestSchema ||
		m.Historical.ManifestPath != HistoricalManifestPath ||
		!IsValidSHA256(m.Historical.ManifestSHA256) ||
		m.Historical.FileCount <= 0 ||
		len(m.Historical.Sources) == 0 || len(m.Historical.Sources) > DefaultBudgets().MaxSlots {
		return fmt.Errorf("%w: invalid historical pin", ErrManifestMismatch)
	}
	if len(m.Models) == 0 || len(m.Models) > DefaultBudgets().MaxSlots || len(m.SplitOwnership) != 5 {
		return fmt.Errorf("%w: invalid models or split_ownership bounds", ErrManifestMismatch)
	}
	if !slices.Equal(m.EventOrder, defaultEventOrder) {
		return fmt.Errorf("%w: invalid event_order", ErrManifestMismatch)
	}
	if !IsValidID(m.LogicalTimeUnit) || !IsValidID(m.WallTimeUnit) {
		return fmt.Errorf("%w: invalid time unit", ErrInvalidID)
	}
	if err := m.Budgets.Validate(); err != nil {
		return err
	}
	if !m.VerificationBoundary.ChallengeNoGrants ||
		!m.VerificationBoundary.ChallengeNoSelfOriginCount ||
		!m.VerificationBoundary.ViewAnswerNoWorkerIDs ||
		!m.VerificationBoundary.ViewAnswerNoAnswerKey ||
		!m.VerificationBoundary.ViewAnswerNoFaultLabels ||
		!m.VerificationBoundary.ResolutionEvaluatorOnly ||
		m.VerificationBoundary.PracticeOutcomeSplit != SplitPractice ||
		!m.VerificationBoundary.PracticeOutcomeRequiresVerified {
		return fmt.Errorf("%w: weakened verification boundary", ErrManifestMismatch)
	}
	return nil
}

// CanonicalJSON validates m and returns its deterministic canonical JSON bytes.
func (m Manifest) CanonicalJSON() ([]byte, error) { return CanonicalJSON(m) }

// Digest returns the lowercase 64-hex SHA-256 digest of m's CanonicalJSON.
func (m Manifest) Digest() (string, error) { return CanonicalDigest(m) }

// VerifyManifest verifies that m is valid and matches the pinned resilience-v1
// manifest, budgets, and historical fixture manifest SHA-256.
func VerifyManifest(m Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	want := DefaultManifest()
	if m.ContractVersion != want.ContractVersion {
		return fmt.Errorf("%w: contract_version %q != %q", ErrManifestMismatch, m.ContractVersion, want.ContractVersion)
	}
	if m.Budgets != want.Budgets {
		return fmt.Errorf("%w: budgets mismatch", ErrManifestMismatch)
	}
	if m.Historical.ManifestSHA256 != HistoricalManifestSHA256 {
		return fmt.Errorf("%w: historical manifest sha256 %q != %q", ErrManifestMismatch, m.Historical.ManifestSHA256, HistoricalManifestSHA256)
	}
	gotRaw, err := m.CanonicalJSON()
	if err != nil {
		return err
	}
	wantRaw, err := want.CanonicalJSON()
	if err != nil {
		return err
	}
	if !bytes.Equal(gotRaw, wantRaw) {
		return fmt.Errorf("%w: manifest digest %s != expected %s", ErrManifestMismatch, SHA256Hex(gotRaw), SHA256Hex(wantRaw))
	}
	return nil
}

// VerifyEmbeddedManifest decodes the checked-in manifest.json and verifies it
// against DefaultManifest().
func VerifyEmbeddedManifest() error {
	var m Manifest
	if err := DecodeValidated(embeddedManifestJSON, &m); err != nil {
		return fmt.Errorf("%w: embedded manifest.json invalid: %v", ErrManifestMismatch, err)
	}
	return VerifyManifest(m)
}

// VerifyHistoricalManifestBytes checks the raw bytes of
// lab/resilience/world/historical/testdata/MANIFEST.json against the pinned
// SHA-256 digest and source metadata.
func VerifyHistoricalManifestBytes(raw []byte) error {
	if len(raw) > maxHistoricalManifestBytes {
		return fmt.Errorf("%w: historical MANIFEST.json exceeds %d bytes: %w", ErrManifestMismatch, maxHistoricalManifestBytes, ErrBudgetExceeded)
	}
	gotSHA := SHA256Hex(raw)
	if gotSHA != HistoricalManifestSHA256 {
		return fmt.Errorf("%w: historical MANIFEST.json sha256 %s != %s", ErrManifestMismatch, gotSHA, HistoricalManifestSHA256)
	}
	var parsed struct {
		Schema    string `json:"schema"`
		FileCount int    `json:"file_count"`
		Sources   map[string]struct {
			Rev    string `json:"rev"`
			Prefix string `json:"prefix"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("%w: parse historical MANIFEST.json: %v", ErrManifestMismatch, err)
	}
	if parsed.Schema != HistoricalManifestSchema || parsed.FileCount != HistoricalFileCount {
		return fmt.Errorf("%w: unexpected historical schema/count (%q, %d)", ErrManifestMismatch, parsed.Schema, parsed.FileCount)
	}
	if parsed.Sources["nectere"].Rev != HistoricalNectereRev || parsed.Sources["memoria"].Rev != HistoricalMemoriaRev {
		return fmt.Errorf("%w: unexpected historical source revisions", ErrManifestMismatch)
	}
	return nil
}

func readBoundedRootFile(root *os.Root, relPath string, limit int64) ([]byte, error) {
	info, err := root.Lstat(relPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", relPath)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%w: %s size %d exceeds %d bytes", ErrBudgetExceeded, relPath, info.Size(), limit)
	}
	f, err := root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrBudgetExceeded, relPath, limit)
	}
	return raw, nil
}

// VerifyRepoManifests verifies both checked-in manifests under repoRoot.
func VerifyRepoManifests(repoRoot string) error {
	if repoRoot == "" {
		return fmt.Errorf("%w: empty repoRoot", ErrInvalidInputPath)
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		return fmt.Errorf("%w: open root %q: %w", ErrManifestMismatch, repoRoot, err)
	}
	defer root.Close()
	specRaw, err := readBoundedRootFile(root, SpecManifestRelPath, MaxContractBytes)
	if err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrManifestMismatch, SpecManifestRelPath, err)
	}
	var m Manifest
	if err := DecodeValidated(specRaw, &m); err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrManifestMismatch, SpecManifestRelPath, err)
	}
	if err := VerifyManifest(m); err != nil {
		return err
	}
	histRaw, err := readBoundedRootFile(root, HistoricalManifestPath, maxHistoricalManifestBytes)
	if err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrManifestMismatch, HistoricalManifestPath, err)
	}
	return VerifyHistoricalManifestBytes(histRaw)
}

// ErrInvalidInputPath reports a missing or invalid filesystem root path.
var ErrInvalidInputPath = fmt.Errorf("%w: invalid root path", ErrInvalidContract)
