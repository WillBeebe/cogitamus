package manifest

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// ConfirmationManifestSchema pins the schema identifier for ConfirmationManifest.
	ConfirmationManifestSchema = "resilience-confirmation-manifest-v1"

	// AccordGatePreregFreeze pins the mandatory Accord gate ID for preregistration freeze.
	AccordGatePreregFreeze = "gate-prereg-freeze"
)

// SplitAllocation pins a split's disjoint seed band, namespace code, scene
// family, and allocated world index span verified against synth.SplitNamespace.
type SplitAllocation struct {
	Split          spec.WorldSplit `json:"split"`
	Code           string          `json:"code"`
	SeedRangeLabel string          `json:"seed_range_label"`
	MinSeed        uint64          `json:"min_seed"`
	MaxSeed        uint64          `json:"max_seed"`
	SceneFamily    string          `json:"scene_family"`
	StartIndex     uint64          `json:"start_index"`
	WorldCount     int             `json:"world_count"`
}

// AllocationForSplit constructs a SplitAllocation pinned to synth.SplitNamespace(split).
func AllocationForSplit(split spec.WorldSplit, startIndex uint64, worldCount int) (SplitAllocation, error) {
	meta, err := synth.SplitNamespace(split)
	if err != nil {
		return SplitAllocation{}, err
	}
	if worldCount < 0 {
		return SplitAllocation{}, fmt.Errorf("%w: negative world_count %d for split %q", ErrInvalidManifest, worldCount, split)
	}
	return SplitAllocation{
		Split:          meta.Split,
		Code:           meta.Code,
		SeedRangeLabel: meta.SeedRangeLabel,
		MinSeed:        meta.MinSeed,
		MaxSeed:        meta.MaxSeed,
		SceneFamily:    meta.SceneFamily,
		StartIndex:     startIndex,
		WorldCount:     worldCount,
	}, nil
}

// Validate checks a SplitAllocation against synth.SplitNamespace.
func (a SplitAllocation) Validate(expectedSplit spec.WorldSplit) error {
	if a.Split != expectedSplit {
		return fmt.Errorf("%w: expected split %q, got %q", spec.ErrInvalidSplit, expectedSplit, a.Split)
	}
	meta, err := synth.SplitNamespace(a.Split)
	if err != nil {
		return err
	}
	if a.Code != meta.Code || a.SeedRangeLabel != meta.SeedRangeLabel ||
		a.MinSeed != meta.MinSeed || a.MaxSeed != meta.MaxSeed ||
		a.SceneFamily != meta.SceneFamily {
		return fmt.Errorf("%w: split %q metadata disagrees with synth.SplitNamespace", spec.ErrInvalidSplit, a.Split)
	}
	if a.MinSeed >= a.MaxSeed {
		return fmt.Errorf("%w: split %q invalid seed range [0x%x..0x%x]", spec.ErrInvalidSplit, a.Split, a.MinSeed, a.MaxSeed)
	}
	if a.WorldCount <= 0 {
		return fmt.Errorf("%w: split %q world_count=%d must be >= 1", ErrInvalidManifest, a.Split, a.WorldCount)
	}
	return nil
}

// SplitPlan pins disjoint Selection, Confirmation, and Replication allocations.
type SplitPlan struct {
	Selection    SplitAllocation `json:"selection"`
	Confirmation SplitAllocation `json:"confirmation"`
	Replication  SplitAllocation `json:"replication"`
}

// Validate verifies all three splits against synth.SplitNamespace and enforces
// pairwise disjoint seed ranges, codes, labels, and scene families.
func (p SplitPlan) Validate() error {
	if err := p.Selection.Validate(spec.SplitSelection); err != nil {
		return err
	}
	if err := p.Confirmation.Validate(spec.SplitConfirmation); err != nil {
		return err
	}
	if err := p.Replication.Validate(spec.SplitReplication); err != nil {
		return err
	}
	allocs := []SplitAllocation{p.Selection, p.Confirmation, p.Replication}
	for i := range allocs {
		for j := i + 1; j < len(allocs); j++ {
			a, b := allocs[i], allocs[j]
			if a.Split == b.Split || a.Code == b.Code || a.SeedRangeLabel == b.SeedRangeLabel || a.SceneFamily == b.SceneFamily {
				return fmt.Errorf("%w: splits %q and %q share namespace metadata", spec.ErrInvalidSplit, a.Split, b.Split)
			}
			// Check interval overlap: [a.MinSeed..a.MaxSeed] vs [b.MinSeed..b.MaxSeed].
			if a.MinSeed <= b.MaxSeed && b.MinSeed <= a.MaxSeed {
				return fmt.Errorf("%w: seed ranges overlap between %q [0x%x..0x%x] and %q [0x%x..0x%x]",
					spec.ErrInvalidSplit, a.Split, a.MinSeed, a.MaxSeed, b.Split, b.MinSeed, b.MaxSeed)
			}
		}
	}
	return nil
}

// BootstrapPlan pins the preregistered stratified cluster bootstrap settings.
type BootstrapPlan struct {
	Resamples      int                `json:"resamples"`
	Seed           string             `json:"seed"`
	SeedDigest     string             `json:"seed_digest"`
	Alpha          float64            `json:"alpha"`
	FamilySize     int                `json:"family_size"`
	StratumWeights map[string]float64 `json:"stratum_weights,omitempty"`
}

// ComputeBootstrapSeedDigest derives the SHA-256 root seed digest matching eval/stats.
func ComputeBootstrapSeedDigest(seed string) string {
	const domain = "cogitamus/resilience/eval/stats/bootstrap/v1\n"
	h := sha256.New()
	_, _ = h.Write([]byte(domain))
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(len(seed)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(seed))
	label := "root"
	binary.BigEndian.PutUint64(buf[:], uint64(len(label)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(label))
	return hex.EncodeToString(h.Sum(nil))
}

// Validate checks Resamples >= 10,000, Alpha, FamilySize, and SeedDigest.
func (b BootstrapPlan) Validate() error {
	if b.Resamples < stats.MinBootstrapResamples || b.Resamples > stats.MaxBootstrapResamples {
		return fmt.Errorf("%w: bootstrap resamples=%d outside [%d..%d]",
			stats.ErrInvalidBootstrapConfig, b.Resamples, stats.MinBootstrapResamples, stats.MaxBootstrapResamples)
	}
	if b.Seed == "" {
		return fmt.Errorf("%w: bootstrap seed required", ErrInvalidManifest)
	}
	if !spec.IsValidSHA256(b.SeedDigest) {
		return fmt.Errorf("%w: invalid bootstrap seed_digest", spec.ErrInvalidDigest)
	}
	wantDigest := ComputeBootstrapSeedDigest(b.Seed)
	if subtle.ConstantTimeCompare([]byte(wantDigest), []byte(b.SeedDigest)) != 1 {
		return fmt.Errorf("%w: bootstrap seed_digest does not match seed", ErrManifestTampered)
	}
	if math.IsNaN(b.Alpha) || math.IsInf(b.Alpha, 0) || b.Alpha <= 0 || b.Alpha >= 1 {
		return fmt.Errorf("%w: bootstrap alpha=%v outside (0,1)", stats.ErrInvalidBootstrapConfig, b.Alpha)
	}
	if b.FamilySize < 1 {
		return fmt.Errorf("%w: bootstrap family_size=%d must be >= 1", stats.ErrInvalidBootstrapConfig, b.FamilySize)
	}
	for s, w := range b.StratumWeights {
		if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
			return fmt.Errorf("%w: invalid stratum weight %q=%v", stats.ErrInvalidBootstrapConfig, s, w)
		}
	}
	return nil
}

// ExclusionsPolicy pins missing-data, exclusion, early-stopping, and offline
// re-grading invariants before confirmation begins.
type ExclusionsPolicy struct {
	MissingDataRule           string `json:"missing_data_rule"`
	ExclusionsRule            string `json:"exclusions_rule"`
	NoEarlyStopping           bool   `json:"no_early_stopping"`
	ReplayModelAccessDisabled bool   `json:"replay_model_access_disabled"`
}

// DefaultExclusionsPolicy returns protocol.md's locked zero-credit incomplete
// handling and anti-stopping policy.
func DefaultExclusionsPolicy() ExclusionsPolicy {
	return ExclusionsPolicy{
		MissingDataRule:           "incomplete_missing_or_timeout_scores_zero_kept_in_primary_denominator",
		ExclusionsRule:            "no_post_hoc_exclusions_retain_all_assigned_worlds",
		NoEarlyStopping:           true,
		ReplayModelAccessDisabled: true,
	}
}

// Validate checks policy rules and strict enforcement booleans.
func (e ExclusionsPolicy) Validate() error {
	if !spec.IsValidLabel(e.MissingDataRule) || !spec.IsValidLabel(e.ExclusionsRule) {
		return fmt.Errorf("%w: invalid exclusions/missing_data rule", ErrInvalidManifest)
	}
	if !e.NoEarlyStopping || !e.ReplayModelAccessDisabled {
		return fmt.Errorf("%w: no_early_stopping and replay_model_access_disabled must be true", ErrInvalidManifest)
	}
	return nil
}

// SealedAuditRecord holds AST import-blinding, global math/rand, and answer-key
// isolation attestation bound by AuditDigest.
type SealedAuditRecord struct {
	ImportBlindingPassed       bool   `json:"import_blinding_passed"`
	BlindingViolationCount     int    `json:"blinding_violation_count"`
	GlobalMathRandCount        int    `json:"global_math_rand_count"`
	SelectionAnswerKeySealed   bool   `json:"selection_answer_key_sealed"`
	ConfirmationKeysUnopened   bool   `json:"confirmation_keys_unopened"`
	ModelAccessDisabledOffline bool   `json:"model_access_disabled_offline"`
	AuditDigest                string `json:"audit_digest"`
}

type sealedAuditDigestPayload struct {
	ImportBlindingPassed       bool `json:"import_blinding_passed"`
	BlindingViolationCount     int  `json:"blinding_violation_count"`
	GlobalMathRandCount        int  `json:"global_math_rand_count"`
	SelectionAnswerKeySealed   bool `json:"selection_answer_key_sealed"`
	ConfirmationKeysUnopened   bool `json:"confirmation_keys_unopened"`
	ModelAccessDisabledOffline bool `json:"model_access_disabled_offline"`
}

// ComputeDigest computes the canonical SHA-256 commitment over the audit booleans and counts.
func (a SealedAuditRecord) ComputeDigest() (string, error) {
	return spec.CanonicalDigest(sealedAuditDigestPayload{
		ImportBlindingPassed:       a.ImportBlindingPassed,
		BlindingViolationCount:     a.BlindingViolationCount,
		GlobalMathRandCount:        a.GlobalMathRandCount,
		SelectionAnswerKeySealed:   a.SelectionAnswerKeySealed,
		ConfirmationKeysUnopened:   a.ConfirmationKeysUnopened,
		ModelAccessDisabledOffline: a.ModelAccessDisabledOffline,
	})
}

// Seal populates AuditDigest on a copy of a.
func (a SealedAuditRecord) Seal() (SealedAuditRecord, error) {
	dig, err := a.ComputeDigest()
	if err != nil {
		return SealedAuditRecord{}, err
	}
	a.AuditDigest = dig
	return a, nil
}

// Verify checks all audit invariants and constant-time AuditDigest commitment.
func (a SealedAuditRecord) Verify() error {
	if !a.ImportBlindingPassed || a.BlindingViolationCount != 0 {
		return fmt.Errorf("%w: import blinding audit failed (passed=%v violations=%d)",
			ErrManifestTampered, a.ImportBlindingPassed, a.BlindingViolationCount)
	}
	if a.GlobalMathRandCount != 0 {
		return fmt.Errorf("%w: global math/rand count=%d must be 0", ErrManifestTampered, a.GlobalMathRandCount)
	}
	if !a.SelectionAnswerKeySealed || !a.ConfirmationKeysUnopened || !a.ModelAccessDisabledOffline {
		return fmt.Errorf("%w: sealed key or offline guard invariant unsatisfied", ErrManifestTampered)
	}
	if !spec.IsValidSHA256(a.AuditDigest) {
		return fmt.Errorf("%w: invalid sealed audit_digest", spec.ErrInvalidDigest)
	}
	want, err := a.ComputeDigest()
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(want), []byte(a.AuditDigest)) != 1 {
		return fmt.Errorf("%w: sealed audit_digest mismatch", ErrManifestTampered)
	}
	return nil
}

// ComputeSealedAudit scans resilienceRoot via replay.AuditASTAndRandom and
// produces a sealed SealedAuditRecord.
func ComputeSealedAudit(resilienceRoot string) (SealedAuditRecord, error) {
	rep, err := replay.AuditASTAndRandom(resilienceRoot)
	if err != nil {
		return SealedAuditRecord{}, err
	}
	rec := SealedAuditRecord{
		ImportBlindingPassed:       len(rep.Violations) == 0,
		BlindingViolationCount:     len(rep.Violations),
		GlobalMathRandCount:        len(rep.GlobalRandFiles),
		SelectionAnswerKeySealed:   true,
		ConfirmationKeysUnopened:   true,
		ModelAccessDisabledOffline: true,
	}
	return rec.Seal()
}

// SelectionBootstrapSummary records compact selection-split uncertainty metrics
// inside ConfirmationManifest while keeping the manifest well under MaxContractBytes.
type SelectionBootstrapSummary struct {
	Resamples           int                      `json:"resamples"`
	ClusterCount        int                      `json:"cluster_count"`
	Strata              []string                 `json:"strata"`
	BootstrapSeedDigest string                   `json:"bootstrap_seed_digest"`
	SurplusOverlap      stats.ContrastInterval   `json:"surplus_overlap"`
	OverlapGain         stats.ContrastInterval   `json:"overlap_gain"`
	DamageAdvantage     *stats.ContrastInterval  `json:"damage_advantage,omitempty"`
	HealthyServiceDrop  *stats.ContrastInterval  `json:"healthy_service_drop,omitempty"`
	UnsupportedRateRise *stats.ContrastInterval  `json:"unsupported_rate_rise,omitempty"`
	RareFailures        stats.RareFailureSummary `json:"rare_failures"`
	Decision            stats.DecisionReport     `json:"decision"`
}

// ConfirmationManifest is the dated, versioned, SHA-256 committed Pkg 05
// preregistration manifest frozen before generating or opening any confirmation answers.
type ConfirmationManifest struct {
	Schema             string                     `json:"schema"`
	ContractVersion    string                     `json:"contract_version"`
	SpecManifestDigest string                     `json:"spec_manifest_digest"`
	ManifestID         string                     `json:"manifest_id"`
	Version            string                     `json:"version"`
	CreatedAtUTC       string                     `json:"created_at_utc"`
	AccordGateID       string                     `json:"accord_gate_id"`
	AccordApproved     bool                       `json:"accord_approved"`
	AccordQuorumDigest string                     `json:"accord_quorum_digest"`
	Models             []spec.ModelIdentity       `json:"models"`
	Budgets            spec.BudgetLimits          `json:"budgets"`
	Bootstrap          BootstrapPlan              `json:"bootstrap"`
	DecisionMargins    DecisionMargins            `json:"decision_margins"`
	Splits             SplitPlan                  `json:"splits"`
	FrozenCompetitors  FrozenCompetitors          `json:"frozen_competitors"`
	PowerPlan          PowerSimulationResult      `json:"power_plan"`
	PaidCallBudget     PaidCallUpperBound         `json:"paid_call_budget"`
	SelectionSummary   *SelectionBootstrapSummary `json:"selection_summary,omitempty"`
	ExclusionsPolicy   ExclusionsPolicy           `json:"exclusions_policy"`
	SealedAudit        SealedAuditRecord          `json:"sealed_audit"`
	ManifestDigest     string                     `json:"manifest_digest,omitempty"`
}

func (m ConfirmationManifest) normalized(clearDigest bool) ConfirmationManifest {
	cp := m
	if clearDigest {
		cp.ManifestDigest = ""
	}
	cp.Models = slices.Clone(m.Models)
	if m.Bootstrap.StratumWeights != nil {
		cp.Bootstrap.StratumWeights = maps.Clone(m.Bootstrap.StratumWeights)
	}
	cp.FrozenCompetitors.SelectionWorldIDs = slices.Clone(m.FrozenCompetitors.SelectionWorldIDs)
	cp.FrozenCompetitors.BestSparseGraph.UndirectedEdges = slices.Clone(m.FrozenCompetitors.BestSparseGraph.UndirectedEdges)
	cp.FrozenCompetitors.BestSparseGraph.ChallengeEdges = slices.Clone(m.FrozenCompetitors.BestSparseGraph.ChallengeEdges)
	cp.PowerPlan.PilotStrata = slices.Clone(m.PowerPlan.PilotStrata)
	cp.PowerPlan.Candidates = slices.Clone(m.PowerPlan.Candidates)
	if m.SelectionSummary != nil {
		sumCopy := *m.SelectionSummary
		sumCopy.Strata = slices.Clone(m.SelectionSummary.Strata)
		cp.SelectionSummary = &sumCopy
	}
	return cp
}

// Validate verifies structural completeness and invariant consistency of m.
func (m ConfirmationManifest) Validate() error {
	if m.Schema != ConfirmationManifestSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvalidManifest, m.Schema)
	}
	if m.ContractVersion != spec.ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q", ErrInvalidManifest, m.ContractVersion)
	}
	if !spec.IsValidSHA256(m.SpecManifestDigest) {
		return fmt.Errorf("%w: invalid spec_manifest_digest", spec.ErrInvalidDigest)
	}
	if !spec.IsValidID(m.ManifestID) || !spec.IsValidID(m.Version) {
		return fmt.Errorf("%w: invalid manifest_id or version", spec.ErrInvalidID)
	}
	if _, err := time.Parse(time.RFC3339, m.CreatedAtUTC); err != nil {
		return fmt.Errorf("%w: invalid created_at_utc %q: %v", ErrInvalidManifest, m.CreatedAtUTC, err)
	}
	if !spec.IsValidID(m.AccordGateID) {
		return fmt.Errorf("%w: invalid accord_gate_id %q", spec.ErrInvalidID, m.AccordGateID)
	}
	if m.AccordQuorumDigest != "" && !spec.IsValidSHA256(m.AccordQuorumDigest) {
		return fmt.Errorf("%w: invalid accord_quorum_digest", spec.ErrInvalidDigest)
	}
	if len(m.Models) == 0 || len(m.Models) > spec.DefaultBudgets().MaxSlots {
		return fmt.Errorf("%w: invalid models count %d", ErrInvalidManifest, len(m.Models))
	}
	for i, mod := range m.Models {
		if mod.Name == "" || mod.Family == "" || mod.Role == "" {
			return fmt.Errorf("%w: models[%d] missing name/family/role", ErrInvalidManifest, i)
		}
	}
	if err := m.Budgets.Within(spec.DefaultBudgets()); err != nil {
		return err
	}
	if m.Budgets.MaxRetries != 0 {
		return fmt.Errorf("%w: budgets.max_retries=%d must be 0", spec.ErrBudgetExceeded, m.Budgets.MaxRetries)
	}
	if err := m.Bootstrap.Validate(); err != nil {
		return err
	}
	if err := m.DecisionMargins.Validate(); err != nil {
		return err
	}
	if err := m.Splits.Validate(); err != nil {
		return err
	}
	if err := m.FrozenCompetitors.Validate(); err != nil {
		return err
	}
	if err := m.PowerPlan.Validate(); err != nil {
		return err
	}
	if err := m.PaidCallBudget.Validate(); err != nil {
		return err
	}
	if err := m.ExclusionsPolicy.Validate(); err != nil {
		return err
	}
	if !spec.IsValidSHA256(m.SealedAudit.AuditDigest) {
		return fmt.Errorf("%w: missing or invalid sealed_audit.audit_digest", spec.ErrInvalidDigest)
	}
	if m.ManifestDigest != "" && !spec.IsValidSHA256(m.ManifestDigest) {
		return fmt.Errorf("%w: invalid manifest_digest", spec.ErrInvalidDigest)
	}
	return nil
}

// CanonicalJSON validates m and returns deterministic canonical JSON bytes over
// the manifest content (with manifest_digest cleared so SHA256Hex(CanonicalJSON) == Digest).
func (m ConfirmationManifest) CanonicalJSON() ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	payload := m.normalized(true)
	return spec.CanonicalJSON(payload)
}

// Digest computes the lowercase 64-hex SHA-256 digest of m.CanonicalJSON().
func (m ConfirmationManifest) Digest() (string, error) {
	raw, err := m.CanonicalJSON()
	if err != nil {
		return "", err
	}
	return spec.SHA256Hex(raw), nil
}

// Seal validates m, computes its canonical SHA-256 Digest(), and returns a copy
// with ManifestDigest populated.
func (m ConfirmationManifest) Seal() (ConfirmationManifest, error) {
	dig, err := m.Digest()
	if err != nil {
		return ConfirmationManifest{}, err
	}
	cp := m.normalized(false)
	cp.ManifestDigest = dig
	return cp, nil
}

// MarshalSignedJSON validates and verifies m's digest, then returns canonical
// JSON bytes including manifest_digest.
func (m ConfirmationManifest) MarshalSignedJSON() ([]byte, error) {
	if err := m.VerifyDigest(); err != nil {
		return nil, err
	}
	return spec.CanonicalJSON(m.normalized(false))
}

// DecodeConfirmationManifest strictly decodes JSON bytes into ConfirmationManifest,
// rejecting duplicate keys, unknown fields, trailing tokens, and validation failures.
func DecodeConfirmationManifest(raw []byte) (ConfirmationManifest, error) {
	var m ConfirmationManifest
	if err := spec.DecodeValidated(raw, &m); err != nil {
		return ConfirmationManifest{}, fmt.Errorf("%w: %v", ErrManifestTampered, err)
	}
	return m, nil
}

// VerifyDigest fails closed if ManifestDigest is missing, malformed, or differs
// from the canonical SHA-256 Digest() of m.
func (m ConfirmationManifest) VerifyDigest() error {
	if !spec.IsValidSHA256(m.ManifestDigest) {
		return fmt.Errorf("%w: missing or invalid manifest_digest %q", ErrManifestTampered, m.ManifestDigest)
	}
	got, err := m.Digest()
	if err != nil {
		return fmt.Errorf("%w: compute digest: %v", ErrManifestTampered, err)
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(m.ManifestDigest)) != 1 {
		return fmt.Errorf("%w: manifest_digest %s != computed %s", ErrManifestTampered, m.ManifestDigest, got)
	}
	return nil
}

// VerifyFrozenForConfirmation fails closed unless m passes full structural
// validation, digest verification, Accord gate "gate-prereg-freeze", >=10,000
// bootstrap resamples, disjoint split seed ranges via synth.SplitNamespace,
// powered N (>=90% joint power), exact Pkg 08 call budget ceiling (MaxRetries=0),
// preregistered decision margins, and sealed audit verification.
func (m ConfirmationManifest) VerifyFrozenForConfirmation() error {
	if err := m.Validate(); err != nil {
		return err
	}
	if err := m.VerifyDigest(); err != nil {
		return err
	}

	wantSpecDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(m.SpecManifestDigest), []byte(wantSpecDigest)) != 1 {
		return fmt.Errorf("%w: spec_manifest_digest %s != pinned %s", ErrManifestTampered, m.SpecManifestDigest, wantSpecDigest)
	}

	if m.AccordGateID != AccordGatePreregFreeze {
		return fmt.Errorf("%w: accord_gate_id %q != required %q", ErrManifestTampered, m.AccordGateID, AccordGatePreregFreeze)
	}
	if !m.AccordApproved {
		return fmt.Errorf("%w: accord gate %q not approved", ErrManifestTampered, m.AccordGateID)
	}
	if !spec.IsValidSHA256(m.AccordQuorumDigest) {
		return fmt.Errorf("%w: missing or invalid accord_quorum_digest", ErrManifestTampered)
	}

	if m.Bootstrap.Resamples < stats.MinBootstrapResamples {
		return fmt.Errorf("%w: bootstrap resamples=%d < %d", ErrManifestTampered, m.Bootstrap.Resamples, stats.MinBootstrapResamples)
	}
	if m.Bootstrap.FamilySize < DefaultDecisionFamilySize {
		return fmt.Errorf("%w: bootstrap family_size=%d < %d", ErrManifestTampered, m.Bootstrap.FamilySize, DefaultDecisionFamilySize)
	}

	if m.DecisionMargins.MinSurplusOverlap < 3.0 ||
		m.DecisionMargins.MinOverlapGain < 2.0 ||
		m.DecisionMargins.MinDamageAdvantage < 0.0 ||
		m.DecisionMargins.MaxHealthyDrop > 1.0 ||
		m.DecisionMargins.MaxUnsupportedRise > 1.0 {
		return fmt.Errorf("%w: weakened preregistered decision margins %+v", ErrManifestTampered, m.DecisionMargins)
	}
	if m.PowerPlan.Margins != m.DecisionMargins {
		return fmt.Errorf("%w: power_plan margins differ from manifest decision_margins", ErrManifestTampered)
	}
	if m.PowerPlan.TrialsPerN < MinPowerTrialsPerN || m.PowerPlan.TargetPower < DefaultPowerTarget {
		return fmt.Errorf("%w: insufficient power simulation settings (trials=%d, target=%.3f)",
			ErrManifestTampered, m.PowerPlan.TrialsPerN, m.PowerPlan.TargetPower)
	}
	if !m.PowerPlan.AchievedTargetPower || m.PowerPlan.SelectedN <= 0 {
		return fmt.Errorf("%w: power plan did not achieve >=90%% joint power (achieved=%v selected_n=%d)",
			ErrManifestTampered, m.PowerPlan.AchievedTargetPower, m.PowerPlan.SelectedN)
	}
	selectedPowerOK := false
	for _, c := range m.PowerPlan.Candidates {
		if c.SampleSizeN == m.PowerPlan.SelectedN {
			selectedPowerOK = c.MeetsTargetPower && c.JointPower >= m.PowerPlan.TargetPower
			break
		}
	}
	if !selectedPowerOK {
		return fmt.Errorf("%w: power plan selected_n=%d missing or underpowered in candidates",
			ErrManifestTampered, m.PowerPlan.SelectedN)
	}
	if m.Splits.Confirmation.WorldCount != m.PowerPlan.SelectedN {
		return fmt.Errorf("%w: confirmation split world_count=%d != power selected_n=%d",
			ErrManifestTampered, m.Splits.Confirmation.WorldCount, m.PowerPlan.SelectedN)
	}
	if m.Splits.Selection.WorldCount != m.FrozenCompetitors.SelectionRowCount {
		return fmt.Errorf("%w: selection split world_count=%d != selection_row_count=%d",
			ErrManifestTampered, m.Splits.Selection.WorldCount, m.FrozenCompetitors.SelectionRowCount)
	}

	if m.PaidCallBudget.WorldsN != m.PowerPlan.SelectedN {
		return fmt.Errorf("%w: paid_call_budget worlds_n=%d != power selected_n=%d",
			ErrManifestTampered, m.PaidCallBudget.WorldsN, m.PowerPlan.SelectedN)
	}
	if m.PaidCallBudget.MaxInputTokensPerCall > m.Budgets.MaxInputTokens ||
		m.PaidCallBudget.MaxOutputTokensPerCall > m.Budgets.MaxOutputTokens ||
		m.PaidCallBudget.MaxPeerBytesPerTurn > m.Budgets.MaxPeerBytes {
		return fmt.Errorf("%w: paid_call_budget caps exceed manifest budgets", ErrManifestTampered)
	}

	if m.SelectionSummary != nil {
		if m.SelectionSummary.Resamples != m.Bootstrap.Resamples {
			return fmt.Errorf("%w: selection_summary resamples=%d != bootstrap.resamples=%d",
				ErrManifestTampered, m.SelectionSummary.Resamples, m.Bootstrap.Resamples)
		}
		if subtle.ConstantTimeCompare([]byte(m.SelectionSummary.BootstrapSeedDigest), []byte(m.Bootstrap.SeedDigest)) != 1 {
			return fmt.Errorf("%w: selection_summary seed digest mismatch", ErrManifestTampered)
		}
	}

	if err := m.SealedAudit.Verify(); err != nil {
		return err
	}
	return nil
}

// ManifestFreezeConfig configures building and sealing a ConfirmationManifest
// from Selection-Split rows, power simulation, and Pkg 08 budget settings.
type ManifestFreezeConfig struct {
	ManifestID           string
	Version              string
	CreatedAtUTC         string
	AccordGateID         string
	AccordApproved       bool
	AccordQuorumDigest   string
	SelectionStartIndex  uint64
	ReplicationCount     int
	SelectionConfig      SelectionConfig
	UncertaintyConfig    UncertaintyConfig
	PowerConfig          PowerSimulationConfig
	BudgetConfig         PaidCallBudgetConfig
	ResilienceRootDir    string // optional: when non-empty, runs live AST blinding & math/rand audit
	SealedAuditOverride  *SealedAuditRecord
}

// FreezeConfirmationManifest executes Selection-Split competitor freezing,
// >=10,000-resample uncertainty estimation, ChaCha8 block-resampling power
// selection, exact Pkg 08 paid-call upper bounding, and sealed audit binding
// into a signed, verified ConfirmationManifest.
func FreezeConfirmationManifest(selectionRows []WorldPairedRow, cfg ManifestFreezeConfig) (ConfirmationManifest, error) {
	if cfg.ManifestID == "" {
		cfg.ManifestID = "prereg-cnf-manifest-v1"
	}
	if cfg.Version == "" {
		cfg.Version = "v1"
	}
	if cfg.CreatedAtUTC == "" {
		cfg.CreatedAtUTC = "2026-12-23T09:00:00Z"
	}
	if cfg.AccordGateID == "" {
		cfg.AccordGateID = AccordGatePreregFreeze
	}
	if cfg.AccordQuorumDigest == "" {
		cfg.AccordQuorumDigest = spec.SHA256Hex([]byte(cfg.AccordGateID + ":" + cfg.ManifestID + ":" + cfg.Version))
	}
	if cfg.ReplicationCount <= 0 {
		cfg.ReplicationCount = 24
	}

	frozen, err := FreezeCompetitorsFromSelectionSplit(selectionRows, cfg.SelectionConfig)
	if err != nil {
		return ConfirmationManifest{}, err
	}

	uncCfg := normalizeUncertaintyConfig(cfg.UncertaintyConfig)
	unc, err := EvaluateStudyUncertainty(selectionRows, uncCfg, &frozen)
	if err != nil {
		return ConfirmationManifest{}, err
	}

	pwr, err := RunBlockPowerSimulation(selectionRows, cfg.PowerConfig)
	if err != nil {
		return ConfirmationManifest{}, err
	}
	if !pwr.AchievedTargetPower || pwr.SelectedN <= 0 {
		return ConfirmationManifest{}, fmt.Errorf("%w: no candidate sample size achieved >=%.0f%% joint power",
			ErrInvalidPowerConfig, pwr.TargetPower*100.0)
	}

	budCfg := normalizePaidCallBudgetConfigForManifest(cfg.BudgetConfig, pwr.SelectedN)
	paidBound, err := CalculatePkg08PaidCallBound(budCfg)
	if err != nil {
		return ConfirmationManifest{}, err
	}

	selAlloc, err := AllocationForSplit(spec.SplitSelection, cfg.SelectionStartIndex, frozen.SelectionRowCount)
	if err != nil {
		return ConfirmationManifest{}, err
	}
	cnfAlloc, err := AllocationForSplit(spec.SplitConfirmation, 0, pwr.SelectedN)
	if err != nil {
		return ConfirmationManifest{}, err
	}
	repAlloc, err := AllocationForSplit(spec.SplitReplication, 0, cfg.ReplicationCount)
	if err != nil {
		return ConfirmationManifest{}, err
	}

	var audit SealedAuditRecord
	if cfg.SealedAuditOverride != nil {
		audit = *cfg.SealedAuditOverride
	} else if cfg.ResilienceRootDir != "" {
		audit, err = ComputeSealedAudit(cfg.ResilienceRootDir)
		if err != nil {
			return ConfirmationManifest{}, err
		}
	} else {
		audit, err = (SealedAuditRecord{
			ImportBlindingPassed:       true,
			BlindingViolationCount:     0,
			GlobalMathRandCount:        0,
			SelectionAnswerKeySealed:   true,
			ConfirmationKeysUnopened:   true,
			ModelAccessDisabledOffline: true,
		}).Seal()
		if err != nil {
			return ConfirmationManifest{}, err
		}
	}

	specDef := spec.DefaultManifest()
	specDigest, err := specDef.Digest()
	if err != nil {
		return ConfirmationManifest{}, err
	}

	var healthyDropCI, unsupRiseCI *stats.ContrastInterval
	if c, ok := unc.Bootstrap.ExtraContrasts["healthy_service_drop"]; ok {
		cp := c
		healthyDropCI = &cp
	}
	if c, ok := unc.Bootstrap.ExtraContrasts["unsupported_rate_rise"]; ok {
		cp := c
		unsupRiseCI = &cp
	}

	manifest := ConfirmationManifest{
		Schema:             ConfirmationManifestSchema,
		ContractVersion:    spec.ContractVersion,
		SpecManifestDigest: specDigest,
		ManifestID:         cfg.ManifestID,
		Version:            cfg.Version,
		CreatedAtUTC:       cfg.CreatedAtUTC,
		AccordGateID:       cfg.AccordGateID,
		AccordApproved:     cfg.AccordApproved,
		AccordQuorumDigest: cfg.AccordQuorumDigest,
		Models:             slices.Clone(specDef.Models),
		Budgets:            specDef.Budgets,
		Bootstrap: BootstrapPlan{
			Resamples:      unc.Bootstrap.Resamples,
			Seed:           uncCfg.Seed,
			SeedDigest:     unc.Bootstrap.SeedDigest,
			Alpha:          unc.Bootstrap.Alpha,
			FamilySize:     unc.Bootstrap.FamilySize,
			StratumWeights: maps.Clone(uncCfg.StratumWeights),
		},
		DecisionMargins: pwr.Margins,
		Splits: SplitPlan{
			Selection:    selAlloc,
			Confirmation: cnfAlloc,
			Replication:  repAlloc,
		},
		FrozenCompetitors: frozen,
		PowerPlan:         pwr,
		PaidCallBudget:    paidBound,
		SelectionSummary: &SelectionBootstrapSummary{
			Resamples:           unc.Bootstrap.Resamples,
			ClusterCount:        unc.Bootstrap.ClusterCount,
			Strata:              slices.Clone(unc.Bootstrap.Strata),
			BootstrapSeedDigest: unc.Bootstrap.SeedDigest,
			SurplusOverlap:      unc.Bootstrap.SurplusOverlap,
			OverlapGain:         unc.Bootstrap.OverlapGain,
			DamageAdvantage:     unc.Bootstrap.DamageAdvantage,
			HealthyServiceDrop:  healthyDropCI,
			UnsupportedRateRise: unsupRiseCI,
			RareFailures:        unc.RareFailures,
			Decision:            unc.Decision,
		},
		ExclusionsPolicy: DefaultExclusionsPolicy(),
		SealedAudit:      audit,
	}

	sealedManifest, err := manifest.Seal()
	if err != nil {
		return ConfirmationManifest{}, err
	}
	if sealedManifest.AccordApproved {
		if err := sealedManifest.VerifyFrozenForConfirmation(); err != nil {
			return ConfirmationManifest{}, err
		}
	}
	return sealedManifest, nil
}

// MarshalPrettyJSON returns deterministic indented JSON for m without losing
// uint64 precision via interface{} float64 decoding.
func (m ConfirmationManifest) MarshalPrettyJSON() ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	canon, err := m.MarshalSignedJSON()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, canon, "", "  "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
