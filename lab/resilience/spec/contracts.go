package spec

import (
	"errors"
	"fmt"
	"slices"
)

const (
	RunPlanSchema         = "resilience-run-plan-v1"
	ReceiptSchema         = "resilience-receipt-v1"
	ResolutionSchema      = "resilience-resolution-v1"
	PracticeOutcomeSchema = "resilience-practice-outcome-v1"
)

var (
	ErrInvalidContract   = errors.New("spec: invalid contract")
	ErrInvalidVocab      = errors.New("spec: invalid scene vocabulary")
	ErrInvalidID         = errors.New("spec: invalid identifier")
	ErrInvalidDigest     = errors.New("spec: invalid sha256 digest")
	ErrBudgetExceeded    = errors.New("spec: budget exceeded")
	ErrMissingRoot       = errors.New("spec: missing observation root or parent")
	ErrLineageCycle      = errors.New("spec: observation lineage cycle")
	ErrRootMismatch      = errors.New("spec: derived observation root mismatch")
	ErrHiddenCauseLeak   = errors.New("spec: hidden cause marker in worker-facing label")
	ErrInvalidSplit      = errors.New("spec: invalid split for operation")
	ErrUnverifiedOutcome = errors.New("spec: unverified practice outcome")
	ErrNonCanonical      = errors.New("spec: noncanonical json")
	ErrDuplicateKey      = errors.New("spec: duplicate json key")
	ErrManifestMismatch  = errors.New("spec: manifest verification failed")
)

var defaultEventOrder = []string{
	"observe",
	"propose",
	"exchange",
	"resolve",
	"freeze",
	"answer",
	"seal",
	"grade",
}

// DefaultEventOrder returns the pinned episode lifecycle order.
func DefaultEventOrder() []string { return slices.Clone(defaultEventOrder) }

// BudgetLimits defines bounded resource caps pinned by resilience-v1.
type BudgetLimits struct {
	MaxObservations         int   `json:"max_observations"`
	MaxFramesPerObservation int   `json:"max_frames_per_observation"`
	MaxProbes               int   `json:"max_probes"`
	MaxSlots                int   `json:"max_slots"`
	MaxChallengeRounds      int   `json:"max_challenge_rounds"`
	MaxChallengesPerCheck   int   `json:"max_challenges_per_check"`
	MaxSourceRefs           int   `json:"max_source_refs"`
	MaxEvidenceIDs          int   `json:"max_evidence_ids"`
	MaxCitations            int   `json:"max_citations"`
	MaxSupportSets          int   `json:"max_support_sets"`
	MaxCalls                int   `json:"max_calls"`
	MaxInputTokens          int   `json:"max_input_tokens"`
	MaxOutputTokens         int   `json:"max_output_tokens"`
	MaxPeerBytes            int   `json:"max_peer_bytes"`
	MaxRetries              int   `json:"max_retries"`
	MaxDeadlineMS           int64 `json:"max_deadline_ms"`
	MaxMemorySlots          int   `json:"max_memory_slots"`
}

// DefaultBudgets returns the frozen resource limits for resilience-v1.
func DefaultBudgets() BudgetLimits {
	return BudgetLimits{
		MaxObservations:         8,
		MaxFramesPerObservation: 3,
		MaxProbes:               16,
		MaxSlots:                18,
		MaxChallengeRounds:      1,
		MaxChallengesPerCheck:   4,
		MaxSourceRefs:           8,
		MaxEvidenceIDs:          16,
		MaxCitations:            4,
		MaxSupportSets:          8,
		MaxCalls:                64,
		MaxInputTokens:          4096,
		MaxOutputTokens:         1024,
		MaxPeerBytes:            4096,
		MaxRetries:              0,
		MaxDeadlineMS:           30000,
		MaxMemorySlots:          8,
	}
}

// Validate checks that every budget limit is positive (with MaxRetries >= 0).
func (b BudgetLimits) Validate() error {
	if b.MaxObservations <= 0 || b.MaxFramesPerObservation <= 0 ||
		b.MaxProbes <= 0 || b.MaxSlots <= 0 || b.MaxChallengeRounds <= 0 ||
		b.MaxChallengesPerCheck <= 0 || b.MaxSourceRefs <= 0 ||
		b.MaxEvidenceIDs <= 0 || b.MaxCitations <= 0 || b.MaxSupportSets <= 0 ||
		b.MaxCalls <= 0 || b.MaxInputTokens <= 0 || b.MaxOutputTokens <= 0 ||
		b.MaxPeerBytes <= 0 || b.MaxRetries < 0 || b.MaxDeadlineMS <= 0 ||
		b.MaxMemorySlots <= 0 {
		return fmt.Errorf("%w: non-positive budget limit", ErrBudgetExceeded)
	}
	return nil
}

// Within checks that b does not exceed cap on any dimension.
func (b BudgetLimits) Within(cap BudgetLimits) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if b.MaxObservations > cap.MaxObservations ||
		b.MaxFramesPerObservation > cap.MaxFramesPerObservation ||
		b.MaxProbes > cap.MaxProbes ||
		b.MaxSlots > cap.MaxSlots ||
		b.MaxChallengeRounds > cap.MaxChallengeRounds ||
		b.MaxChallengesPerCheck > cap.MaxChallengesPerCheck ||
		b.MaxSourceRefs > cap.MaxSourceRefs ||
		b.MaxEvidenceIDs > cap.MaxEvidenceIDs ||
		b.MaxCitations > cap.MaxCitations ||
		b.MaxSupportSets > cap.MaxSupportSets ||
		b.MaxCalls > cap.MaxCalls ||
		b.MaxInputTokens > cap.MaxInputTokens ||
		b.MaxOutputTokens > cap.MaxOutputTokens ||
		b.MaxPeerBytes > cap.MaxPeerBytes ||
		b.MaxRetries > cap.MaxRetries ||
		b.MaxDeadlineMS > cap.MaxDeadlineMS ||
		b.MaxMemorySlots > cap.MaxMemorySlots {
		return fmt.Errorf("%w: run budgets exceed manifest ceiling", ErrBudgetExceeded)
	}
	return nil
}

// ControlMask selects which of the four experimental checks (D, N, L, C) are active.
type ControlMask struct {
	Depth      bool `json:"depth"`
	Noise      bool `json:"noise"`
	Lateral    bool `json:"lateral"`
	ThreeSixty bool `json:"three_sixty"`
}

// Has reports whether switch role r is enabled in m.
func (m ControlMask) Has(r SwitchRole) bool {
	switch r {
	case SwitchDepth:
		return m.Depth
	case SwitchNoise:
		return m.Noise
	case SwitchLateral:
		return m.Lateral
	case SwitchThreeSixty:
		return m.ThreeSixty
	default:
		return false
	}
}

// MaskCode returns the canonical switch mask code (e.g. "none", "D", "DNLC").
func (m ControlMask) MaskCode() string {
	var code string
	if m.Depth {
		code += "D"
	}
	if m.Noise {
		code += "N"
	}
	if m.Lateral {
		code += "L"
	}
	if m.ThreeSixty {
		code += "C"
	}
	if code == "" {
		return "none"
	}
	return code
}

// ChallengeEdge specifies an allowed challenge edge between two active checks.
type ChallengeEdge struct {
	From SwitchRole `json:"from"`
	To   SwitchRole `json:"to"`
}

// Validate verifies that From and To are distinct valid switch roles.
func (e ChallengeEdge) Validate() error {
	if !e.From.Valid() || !e.To.Valid() || e.From == e.To {
		return fmt.Errorf("%w: invalid challenge edge %q -> %q", ErrInvalidContract, e.From, e.To)
	}
	return nil
}

func validateChallengeEdges(edges []ChallengeEdge, mask ControlMask, mode ReviewMode) error {
	if mode == ReviewPrivate && len(edges) > 0 {
		return fmt.Errorf("%w: private review cannot enable challenge edges", ErrInvalidContract)
	}
	if len(edges) > 12 {
		return fmt.Errorf("%w: challenge edge count %d exceeds 12", ErrBudgetExceeded, len(edges))
	}
	seen := make(map[ChallengeEdge]struct{}, len(edges))
	for _, edge := range edges {
		if err := edge.Validate(); err != nil {
			return err
		}
		if !mask.Has(edge.From) || !mask.Has(edge.To) {
			return fmt.Errorf("%w: challenge edge %q->%q uses inactive control", ErrInvalidContract, edge.From, edge.To)
		}
		if _, dup := seen[edge]; dup {
			return fmt.Errorf("%w: duplicate challenge edge %q->%q", ErrInvalidContract, edge.From, edge.To)
		}
		seen[edge] = struct{}{}
	}
	return nil
}

// GraphVersions pins the versions of all six orthogonal system graphs.
type GraphVersions struct {
	Physical      string `json:"physical"`
	Communication string `json:"communication"`
	Consultation  string `json:"consultation"`
	Memory        string `json:"memory"`
	Evidence      string `json:"evidence"`
	Authority     string `json:"authority"`
}

// Validate verifies all six graph versions are bounded identifiers.
func (g GraphVersions) Validate() error {
	for _, pair := range []struct {
		name, val string
	}{
		{"physical", g.Physical},
		{"communication", g.Communication},
		{"consultation", g.Consultation},
		{"memory", g.Memory},
		{"evidence", g.Evidence},
		{"authority", g.Authority},
	} {
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid %s graph version %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	return nil
}

// SlotPlacement binds a logical slot to a principal and shared physical dependencies.
type SlotPlacement struct {
	Slot          SlotID `json:"slot"`
	PrincipalID   string `json:"principal_id"`
	ModelID       string `json:"model_id"`
	DeviceDomain  string `json:"device_domain"`
	ServiceDomain string `json:"service_domain"`
	ReplicaDomain string `json:"replica_domain"`
}

// Validate checks slot, principal, model, and failure-domain labels.
func (p SlotPlacement) Validate() error {
	if !p.Slot.Valid() {
		return fmt.Errorf("%w: invalid placement slot %q", ErrInvalidContract, p.Slot)
	}
	for _, pair := range []struct {
		name, val string
	}{
		{"principal_id", p.PrincipalID},
		{"model_id", p.ModelID},
		{"device_domain", p.DeviceDomain},
		{"service_domain", p.ServiceDomain},
		{"replica_domain", p.ReplicaDomain},
	} {
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid %s %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	return nil
}

// VersionPin pins a named policy version and its SHA-256 digest.
type VersionPin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// Validate verifies Name, Version, and 64-hex Digest.
func (v VersionPin) Validate() error {
	if !IsValidID(v.Name) || !IsValidID(v.Version) {
		return fmt.Errorf("%w: invalid policy pin %q@%q", ErrInvalidID, v.Name, v.Version)
	}
	if !IsValidSHA256(v.Digest) {
		return fmt.Errorf("%w: invalid policy digest for %q", ErrInvalidDigest, v.Name)
	}
	return nil
}

// ModelPin pins a model provider, identifier, version, digest, and sampling config.
type ModelPin struct {
	Slot              SlotID `json:"slot"`
	Provider          string `json:"provider"`
	Model             string `json:"model"`
	Version           string `json:"version"`
	Digest            string `json:"digest"`
	TemperatureMillis int    `json:"temperature_millis"`
	Seed              uint64 `json:"seed"`
}

// Validate checks all model pin fields.
func (m ModelPin) Validate() error {
	if !m.Slot.Valid() {
		return fmt.Errorf("%w: invalid model slot %q", ErrInvalidContract, m.Slot)
	}
	if !IsValidID(m.Provider) || !IsValidID(m.Model) || !IsValidID(m.Version) {
		return fmt.Errorf("%w: invalid model identifier", ErrInvalidID)
	}
	if !IsValidSHA256(m.Digest) {
		return fmt.Errorf("%w: invalid model digest for %q", ErrInvalidDigest, m.Model)
	}
	if m.TemperatureMillis < 0 {
		return fmt.Errorf("%w: negative temperature_millis", ErrInvalidContract)
	}
	return nil
}

// ArtifactPin binds an input artifact name, path, SHA-256 digest, and revision.
type ArtifactPin struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Revision string `json:"revision"`
}

// Validate checks all artifact pin fields.
func (a ArtifactPin) Validate() error {
	if !IsValidID(a.Name) || !IsValidID(a.Path) || !IsValidID(a.Revision) {
		return fmt.Errorf("%w: invalid artifact pin %q", ErrInvalidID, a.Name)
	}
	if !IsValidSHA256(a.SHA256) {
		return fmt.Errorf("%w: invalid artifact sha256 for %q", ErrInvalidDigest, a.Name)
	}
	return nil
}

// SeedSchedule records deterministic per-purpose seeds without exposing fault flags.
type SeedSchedule struct {
	WorldSeed       uint64 `json:"world_seed"`
	ObservationSeed uint64 `json:"observation_seed"`
	ControlSeed     uint64 `json:"control_seed"`
	SplitRange      string `json:"split_range"`
}

// Validate checks SeedSchedule fields.
func (s SeedSchedule) Validate() error {
	if !IsValidID(s.SplitRange) {
		return fmt.Errorf("%w: invalid split_range %q", ErrInvalidID, s.SplitRange)
	}
	return nil
}

// RunPlan is Contract 1: host-pinned episode configuration, separate from
// evaluator-only expected answers and fault schedules.
type RunPlan struct {
	Schema              string          `json:"schema"`
	ContractVersion     string          `json:"contract_version"`
	PlanID              string          `json:"plan_id"`
	ManifestDigest      string          `json:"manifest_digest"`
	WorldID             string          `json:"world_id"`
	Split               WorldSplit      `json:"split"`
	Mode                ExecutionMode   `json:"mode"`
	Workload            WorkloadKind    `json:"workload"`
	ScoringRule         string          `json:"scoring_rule"`
	EventOrder          []string        `json:"event_order"`
	LogicalTimeUnit     string          `json:"logical_time_unit"`
	WallTimeUnit        string          `json:"wall_time_unit"`
	ControlMask         ControlMask     `json:"control_mask"`
	ReviewMode          ReviewMode      `json:"review_mode"`
	ChallengeEdges      []ChallengeEdge `json:"challenge_edges"`
	GraphVersions       GraphVersions   `json:"graph_versions"`
	Placement           []SlotPlacement `json:"placement"`
	PermittedPrincipals []string        `json:"permitted_principals"`
	PolicyVersions      []VersionPin    `json:"policy_versions"`
	ModelVersions       []ModelPin      `json:"model_versions"`
	ArtifactDigests     []ArtifactPin   `json:"artifact_digests"`
	Seeds               SeedSchedule    `json:"seeds"`
	Budgets             BudgetLimits    `json:"budgets"`
	FaultScheduleDigest string          `json:"fault_schedule_digest,omitempty"`
}

func (p RunPlan) normalized() RunPlan {
	cp := p
	cp.EventOrder = nonNilSlice(p.EventOrder)
	cp.ChallengeEdges = nonNilSlice(p.ChallengeEdges)
	cp.Placement = nonNilSlice(p.Placement)
	cp.PermittedPrincipals = nonNilSlice(p.PermittedPrincipals)
	cp.PolicyVersions = nonNilSlice(p.PolicyVersions)
	cp.ModelVersions = nonNilSlice(p.ModelVersions)
	cp.ArtifactDigests = nonNilSlice(p.ArtifactDigests)
	return cp
}

func (p RunPlan) normalizedAny() any { return p.normalized() }

// Validate checks all RunPlan fields, budgets, principals, and edge constraints.
func (p RunPlan) Validate() error {
	if p.Schema != RunPlanSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvalidContract, p.Schema)
	}
	if p.ContractVersion != ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q", ErrInvalidContract, p.ContractVersion)
	}
	for _, id := range []string{p.PlanID, p.WorldID, p.ScoringRule, p.LogicalTimeUnit, p.WallTimeUnit} {
		if !IsValidID(id) {
			return fmt.Errorf("%w: invalid RunPlan id %q", ErrInvalidID, id)
		}
	}
	if !IsValidSHA256(p.ManifestDigest) {
		return fmt.Errorf("%w: invalid manifest_digest", ErrInvalidDigest)
	}
	if p.FaultScheduleDigest != "" && !IsValidSHA256(p.FaultScheduleDigest) {
		return fmt.Errorf("%w: invalid fault_schedule_digest", ErrInvalidDigest)
	}
	if !p.Split.Valid() || !p.Mode.Valid() || !p.Workload.Valid() || !p.ReviewMode.Valid() {
		return fmt.Errorf("%w: invalid RunPlan enum", ErrInvalidContract)
	}
	if !slices.Equal(p.EventOrder, defaultEventOrder) {
		return fmt.Errorf("%w: event_order does not match frozen order", ErrInvalidContract)
	}
	if err := validateChallengeEdges(p.ChallengeEdges, p.ControlMask, p.ReviewMode); err != nil {
		return err
	}
	if err := p.GraphVersions.Validate(); err != nil {
		return err
	}
	if err := p.Budgets.Within(DefaultBudgets()); err != nil {
		return err
	}
	if err := validateUniqueIDs(p.PermittedPrincipals, 1, p.Budgets.MaxSlots, "permitted_principals"); err != nil {
		return err
	}
	allowedPrincipals := make(map[string]struct{}, len(p.PermittedPrincipals))
	for _, id := range p.PermittedPrincipals {
		allowedPrincipals[id] = struct{}{}
	}
	if len(p.Placement) == 0 || len(p.Placement) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: invalid placement count %d", ErrBudgetExceeded, len(p.Placement))
	}
	seenSlots := make(map[SlotID]struct{}, len(p.Placement))
	for _, pl := range p.Placement {
		if err := pl.Validate(); err != nil {
			return err
		}
		if _, dup := seenSlots[pl.Slot]; dup {
			return fmt.Errorf("%w: duplicate placement slot %q", ErrInvalidContract, pl.Slot)
		}
		seenSlots[pl.Slot] = struct{}{}
		if _, ok := allowedPrincipals[pl.PrincipalID]; !ok {
			return fmt.Errorf("%w: placement principal %q not in permitted_principals", ErrInvalidContract, pl.PrincipalID)
		}
	}
	if len(p.PolicyVersions) == 0 || len(p.PolicyVersions) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: invalid policy_versions count", ErrInvalidContract)
	}
	seenPolicies := make(map[string]struct{}, len(p.PolicyVersions))
	for _, pv := range p.PolicyVersions {
		if err := pv.Validate(); err != nil {
			return err
		}
		if _, dup := seenPolicies[pv.Name]; dup {
			return fmt.Errorf("%w: duplicate policy_versions entry %q", ErrInvalidContract, pv.Name)
		}
		seenPolicies[pv.Name] = struct{}{}
	}
	if len(p.ModelVersions) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: model_versions count %d exceeds %d", ErrBudgetExceeded, len(p.ModelVersions), p.Budgets.MaxSlots)
	}
	seenModelSlots := make(map[SlotID]struct{}, len(p.ModelVersions))
	for _, mv := range p.ModelVersions {
		if err := mv.Validate(); err != nil {
			return err
		}
		if _, dup := seenModelSlots[mv.Slot]; dup {
			return fmt.Errorf("%w: duplicate model_versions slot %q", ErrInvalidContract, mv.Slot)
		}
		seenModelSlots[mv.Slot] = struct{}{}
	}
	if len(p.ArtifactDigests) > p.Budgets.MaxSlots {
		return fmt.Errorf("%w: artifact_digests count %d exceeds %d", ErrBudgetExceeded, len(p.ArtifactDigests), p.Budgets.MaxSlots)
	}
	seenArtifacts := make(map[string]struct{}, len(p.ArtifactDigests))
	for _, art := range p.ArtifactDigests {
		if err := art.Validate(); err != nil {
			return err
		}
		if _, dup := seenArtifacts[art.Name]; dup {
			return fmt.Errorf("%w: duplicate artifact %q", ErrInvalidContract, art.Name)
		}
		seenArtifacts[art.Name] = struct{}{}
	}
	return p.Seeds.Validate()
}

// CanonicalJSON validates p and returns its deterministic canonical JSON bytes.
func (p RunPlan) CanonicalJSON() ([]byte, error) { return CanonicalJSON(p) }

// Digest returns the lowercase 64-hex SHA-256 digest of p's CanonicalJSON.
func (p RunPlan) Digest() (string, error) { return CanonicalDigest(p) }

// DependencyLabels tracks observable shared acquisition dependencies (device,
// upstream description, prompt, model family, service) separately from hidden
// simulated causes.
type DependencyLabels struct {
	Device              string   `json:"device,omitempty"`
	UpstreamDescription string   `json:"upstream_description,omitempty"`
	Prompt              string   `json:"prompt,omitempty"`
	ModelFamily         string   `json:"model_family,omitempty"`
	Service             string   `json:"service,omitempty"`
	SharedWith          []string `json:"shared_with,omitempty"`
}

// Validate checks every populated dependency label and rejects hidden-cause markers.
func (d DependencyLabels) Validate(selfID string) error {
	for _, pair := range []struct {
		name, val string
	}{
		{"device", d.Device},
		{"upstream_description", d.UpstreamDescription},
		{"prompt", d.Prompt},
		{"model_family", d.ModelFamily},
		{"service", d.Service},
	} {
		if pair.val == "" {
			continue
		}
		if containsHiddenMarker(pair.val) {
			return fmt.Errorf("%w: %s contains forbidden marker", ErrHiddenCauseLeak, pair.name)
		}
		if !IsValidID(pair.val) {
			return fmt.Errorf("%w: invalid dependency %s %q", ErrInvalidID, pair.name, pair.val)
		}
	}
	if err := validateUniqueIDs(d.SharedWith, 0, DefaultBudgets().MaxObservations, "shared_with"); err != nil {
		return err
	}
	for _, id := range d.SharedWith {
		if id == selfID {
			return fmt.Errorf("%w: shared_with cannot contain self %q", ErrInvalidContract, selfID)
		}
		if containsHiddenMarker(id) {
			return fmt.Errorf("%w: shared_with contains forbidden marker", ErrHiddenCauseLeak)
		}
	}
	return nil
}

// Observation is Contract 2: host-assigned observation record with lineage and
// observable dependency labels kept strictly separate from hidden causes.
type Observation struct {
	ID               string            `json:"id"`
	SourceRoot       string            `json:"source_root"`
	ParentIDs        []string          `json:"parent_ids"`
	TransformLineage []string          `json:"transform_lineage"`
	EpisodeID        string            `json:"episode_id"`
	Turn             int               `json:"turn"`
	AcquisitionTime  int64             `json:"acquisition_time"`
	ExpiryTime       int64             `json:"expiry_time"`
	CoordinateFrame  string            `json:"coordinate_frame"`
	FrameHashes      []string          `json:"frame_hashes"`
	PayloadDigest    string            `json:"payload_digest,omitempty"`
	Dependencies     DependencyLabels  `json:"dependencies"`
	Status           ObservationStatus `json:"status"`
}

func (o Observation) normalized() Observation {
	cp := o
	cp.ParentIDs = nonNilSlice(o.ParentIDs)
	cp.TransformLineage = nonNilSlice(o.TransformLineage)
	cp.FrameHashes = nonNilSlice(o.FrameHashes)
	if o.Dependencies.SharedWith != nil && len(o.Dependencies.SharedWith) == 0 {
		cp.Dependencies.SharedWith = nil
	}
	return cp
}

func (o Observation) normalizedAny() any { return o.normalized() }

// Validate checks Observation identifiers, bounds, lineage, hashes, and
// dependency label isolation.
func (o Observation) Validate() error {
	if !IsValidID(o.ID) || !IsValidID(o.SourceRoot) || !IsValidID(o.EpisodeID) || !IsValidID(o.CoordinateFrame) {
		return fmt.Errorf("%w: invalid observation id/root/episode/frame", ErrInvalidID)
	}
	if containsHiddenMarker(o.ID) || containsHiddenMarker(o.SourceRoot) || containsHiddenMarker(o.CoordinateFrame) {
		return fmt.Errorf("%w: observation metadata contains forbidden marker", ErrHiddenCauseLeak)
	}
	if o.Turn < 1 || o.Turn > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: turn %d outside [1..%d]", ErrBudgetExceeded, o.Turn, DefaultBudgets().MaxObservations)
	}
	if o.AcquisitionTime < 0 || o.ExpiryTime <= o.AcquisitionTime {
		return fmt.Errorf("%w: invalid acquisition/expiry times", ErrInvalidContract)
	}
	if !o.Status.Valid() {
		return fmt.Errorf("%w: invalid observation status %q", ErrInvalidContract, o.Status)
	}
	if err := validateUniqueIDs(o.ParentIDs, 0, DefaultBudgets().MaxSourceRefs, "parent_ids"); err != nil {
		return err
	}
	if slices.Contains(o.ParentIDs, o.ID) {
		return fmt.Errorf("%w: observation %q lists itself as parent", ErrLineageCycle, o.ID)
	}
	if len(o.TransformLineage) > DefaultBudgets().MaxSourceRefs*2 {
		return fmt.Errorf("%w: transform_lineage exceeds bound", ErrBudgetExceeded)
	}
	for _, step := range o.TransformLineage {
		if !IsValidID(step) {
			return fmt.Errorf("%w: invalid transform step %q", ErrInvalidID, step)
		}
		if containsHiddenMarker(step) {
			return fmt.Errorf("%w: transform step contains forbidden marker", ErrHiddenCauseLeak)
		}
	}
	if len(o.FrameHashes) > DefaultBudgets().MaxFramesPerObservation {
		return fmt.Errorf("%w: frame_hashes count %d exceeds %d", ErrBudgetExceeded, len(o.FrameHashes), DefaultBudgets().MaxFramesPerObservation)
	}
	for _, fh := range o.FrameHashes {
		if !IsValidSHA256(fh) {
			return fmt.Errorf("%w: invalid frame hash %q", ErrInvalidDigest, fh)
		}
	}
	if o.PayloadDigest != "" && !IsValidSHA256(o.PayloadDigest) {
		return fmt.Errorf("%w: invalid payload_digest", ErrInvalidDigest)
	}
	return o.Dependencies.Validate(o.ID)
}

// CanonicalJSON validates o and returns its deterministic canonical JSON bytes.
func (o Observation) CanonicalJSON() ([]byte, error) { return CanonicalJSON(o) }

// Digest returns the lowercase 64-hex SHA-256 digest of o's CanonicalJSON.
func (o Observation) Digest() (string, error) { return CanonicalDigest(o) }

// DerivedRoots resolves and deduplicates the ancestor SourceRoots for refIDs
// across observations. It rejects empty refIDs, missing observations/parents,
// empty roots, root mismatches on transformed observations, and lineage cycles.
func DerivedRoots(observations []Observation, refIDs ...string) ([]string, error) {
	if len(refIDs) == 0 {
		return nil, fmt.Errorf("%w: no observation references supplied", ErrMissingRoot)
	}
	byID := make(map[string]Observation, len(observations))
	for _, obs := range observations {
		if !IsValidID(obs.ID) {
			return nil, fmt.Errorf("%w: observation id %q", ErrInvalidID, obs.ID)
		}
		if _, dup := byID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidContract, obs.ID)
		}
		byID[obs.ID] = obs
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(observations))
	memo := make(map[string][]string, len(observations))

	var visit func(id string) ([]string, error)
	visit = func(id string) ([]string, error) {
		if id == "" {
			return nil, fmt.Errorf("%w: empty reference id", ErrMissingRoot)
		}
		switch state[id] {
		case visiting:
			return nil, fmt.Errorf("%w: cycle at observation %q", ErrLineageCycle, id)
		case visited:
			return memo[id], nil
		}
		obs, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: observation %q not found", ErrMissingRoot, id)
		}
		state[id] = visiting
		if obs.SourceRoot == "" {
			return nil, fmt.Errorf("%w: observation %q missing source_root", ErrMissingRoot, id)
		}
		if err := obs.Validate(); err != nil {
			return nil, err
		}

		var roots []string
		if len(obs.ParentIDs) == 0 {
			roots = []string{obs.SourceRoot}
		} else {
			rootSet := make(map[string]struct{})
			for _, pid := range obs.ParentIDs {
				pRoots, err := visit(pid)
				if err != nil {
					return nil, err
				}
				for _, r := range pRoots {
					rootSet[r] = struct{}{}
				}
			}
			if _, inherited := rootSet[obs.SourceRoot]; !inherited {
				return nil, fmt.Errorf("%w: observation %q root %q not inherited from parents", ErrRootMismatch, id, obs.SourceRoot)
			}
			roots = make([]string, 0, len(rootSet))
			for r := range rootSet {
				roots = append(roots, r)
			}
			slices.Sort(roots)
		}

		state[id] = visited
		memo[id] = roots
		return roots, nil
	}

	outSet := make(map[string]struct{})
	for _, ref := range refIDs {
		roots, err := visit(ref)
		if err != nil {
			return nil, err
		}
		for _, r := range roots {
			outSet[r] = struct{}{}
		}
	}
	out := make([]string, 0, len(outSet))
	for r := range outSet {
		out = append(out, r)
	}
	slices.Sort(out)
	return out, nil
}

// FieldUnknowns records explicit per-field abstention flags on Estimate.
type FieldUnknowns struct {
	Object     bool `json:"object"`
	Color      bool `json:"color"`
	Horizontal bool `json:"horizontal"`
	Vertical   bool `json:"vertical"`
	Action     bool `json:"action"`
}

// Estimate is Contract 3: immutable revision of a bounded two-axis scene estimate
// without free-form explanations or model/worker identities.
type Estimate struct {
	RevisionID string         `json:"revision_id"`
	EpisodeID  string         `json:"episode_id"`
	Turn       int            `json:"turn"`
	Subject    string         `json:"subject"`
	EventTime  int64          `json:"event_time"`
	Role       EstimateRole   `json:"role"`
	Object     string         `json:"object"`
	Color      string         `json:"color"`
	Horizontal string         `json:"horizontal"`
	Vertical   string         `json:"vertical"`
	Action     string         `json:"action"`
	Unknowns   FieldUnknowns  `json:"unknowns"`
	SourceRefs []string       `json:"source_refs"`
	Status     EstimateStatus `json:"status"`
}

// ExpectedUnknowns computes the FieldUnknowns matching e's five scene attributes.
func (e Estimate) ExpectedUnknowns() FieldUnknowns {
	return FieldUnknowns{
		Object:     e.Object == Unknown,
		Color:      e.Color == Unknown,
		Horizontal: e.Horizontal == Unknown,
		Vertical:   e.Vertical == Unknown,
		Action:     e.Action == Unknown,
	}
}

// WithSyncedUnknowns returns a copy of e with Unknowns populated from its fields.
func (e Estimate) WithSyncedUnknowns() Estimate {
	e.Unknowns = e.ExpectedUnknowns()
	return e
}

func (e Estimate) normalized() Estimate {
	cp := e
	cp.SourceRefs = nonNilSlice(e.SourceRefs)
	return cp
}

func (e Estimate) normalizedAny() any { return e.normalized() }

// Validate checks Estimate scene vocabulary, per-field unknowns consistency,
// bounded IDs, and source reference rules.
func (e Estimate) Validate() error {
	if !IsValidID(e.RevisionID) || !IsValidID(e.EpisodeID) || !IsValidID(e.Subject) {
		return fmt.Errorf("%w: invalid estimate identifier", ErrInvalidID)
	}
	if e.Turn < 1 || e.Turn > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: turn %d outside [1..%d]", ErrBudgetExceeded, e.Turn, DefaultBudgets().MaxObservations)
	}
	if e.EventTime < 0 {
		return fmt.Errorf("%w: negative event_time", ErrInvalidContract)
	}
	if !e.Role.Valid() || !e.Status.Valid() {
		return fmt.Errorf("%w: invalid role or status", ErrInvalidContract)
	}
	for _, pair := range []struct {
		field EstimateField
		val   string
	}{
		{FieldObject, e.Object},
		{FieldColor, e.Color},
		{FieldHorizontal, e.Horizontal},
		{FieldVertical, e.Vertical},
		{FieldAction, e.Action},
	} {
		if err := ValidateSceneField(pair.field, pair.val); err != nil {
			return err
		}
	}
	if e.Unknowns != e.ExpectedUnknowns() {
		return fmt.Errorf("%w: field unknowns %+v mismatch attribute values %+v", ErrInvalidContract, e.Unknowns, e.ExpectedUnknowns())
	}
	if err := validateUniqueIDs(e.SourceRefs, 0, DefaultBudgets().MaxSourceRefs, "source_refs"); err != nil {
		return err
	}
	anyKnown := e.Object != Unknown || e.Color != Unknown || e.Horizontal != Unknown || e.Vertical != Unknown || e.Action != Unknown
	if anyKnown && len(e.SourceRefs) == 0 {
		return fmt.Errorf("%w: known estimate attributes require at least one source_ref", ErrMissingRoot)
	}
	return nil
}

// CanonicalJSON validates e and returns its deterministic canonical JSON bytes.
func (e Estimate) CanonicalJSON() ([]byte, error) { return CanonicalJSON(e) }

// Digest returns the lowercase 64-hex SHA-256 digest of e's CanonicalJSON.
func (e Estimate) Digest() (string, error) { return CanonicalDigest(e) }

// Challenge is Contract 4: bounded control challenge or proposal targeting one
// Estimate revision and field. It carries zero permission-grant fields and zero
// self-declared independent-origin-count fields.
type Challenge struct {
	ChallengeID      string          `json:"challenge_id"`
	EpisodeID        string          `json:"episode_id"`
	SourceCheck      SwitchRole      `json:"source_check"`
	TargetRevisionID string          `json:"target_revision_id"`
	TargetField      EstimateField   `json:"target_field"`
	ReasonCode       ChallengeReason `json:"reason_code"`
	ProposedValue    string          `json:"proposed_value,omitempty"`
	RivalValue       string          `json:"rival_value,omitempty"`
	SupportingRefs   []string        `json:"supporting_refs"`
	ConflictingRefs  []string        `json:"conflicting_refs"`
	RemainingRounds  int             `json:"remaining_rounds"`
	ReplyDeadline    int64           `json:"reply_deadline"`
}

func (c Challenge) normalized() Challenge {
	cp := c
	cp.SupportingRefs = nonNilSlice(c.SupportingRefs)
	cp.ConflictingRefs = nonNilSlice(c.ConflictingRefs)
	return cp
}

func (c Challenge) normalizedAny() any { return c.normalized() }

// Validate checks Challenge fields, target-field vocabulary, disjoint ref sets,
// and round/deadline bounds.
func (c Challenge) Validate() error {
	if !IsValidID(c.ChallengeID) || !IsValidID(c.EpisodeID) || !IsValidID(c.TargetRevisionID) {
		return fmt.Errorf("%w: invalid challenge identifier", ErrInvalidID)
	}
	if !c.SourceCheck.Valid() || !c.TargetField.Valid() || !c.ReasonCode.Valid() {
		return fmt.Errorf("%w: invalid challenge check/field/reason", ErrInvalidContract)
	}
	if c.ProposedValue != "" {
		if err := ValidateSceneField(c.TargetField, c.ProposedValue); err != nil {
			return err
		}
	}
	if c.RivalValue != "" {
		if err := ValidateSceneField(c.TargetField, c.RivalValue); err != nil {
			return err
		}
	}
	if c.ProposedValue != "" && c.RivalValue != "" && c.ProposedValue == c.RivalValue {
		return fmt.Errorf("%w: rival_value %q matches proposed_value", ErrInvalidContract, c.RivalValue)
	}
	if err := validateUniqueIDs(c.SupportingRefs, 0, DefaultBudgets().MaxSourceRefs, "supporting_refs"); err != nil {
		return err
	}
	if err := validateUniqueIDs(c.ConflictingRefs, 0, DefaultBudgets().MaxSourceRefs, "conflicting_refs"); err != nil {
		return err
	}
	for _, ref := range c.SupportingRefs {
		if slices.Contains(c.ConflictingRefs, ref) {
			return fmt.Errorf("%w: ref %q appears in both supporting_refs and conflicting_refs", ErrInvalidContract, ref)
		}
	}
	if c.RemainingRounds < 0 || c.RemainingRounds > DefaultBudgets().MaxChallengeRounds {
		return fmt.Errorf("%w: remaining_rounds %d outside [0..%d]", ErrBudgetExceeded, c.RemainingRounds, DefaultBudgets().MaxChallengeRounds)
	}
	if c.ReplyDeadline <= 0 {
		return fmt.Errorf("%w: reply_deadline must be positive", ErrInvalidContract)
	}
	return nil
}

// CanonicalJSON validates c and returns its deterministic canonical JSON bytes.
func (c Challenge) CanonicalJSON() ([]byte, error) { return CanonicalJSON(c) }

// Digest returns the lowercase 64-hex SHA-256 digest of c's CanonicalJSON.
func (c Challenge) Digest() (string, error) { return CanonicalDigest(c) }

// ViewAnswer is Contract 5: blinded fresh-reader view pin and final answer.
// It carries zero worker identities, answer keys, or fault labels.
type ViewAnswer struct {
	QuestionID            string           `json:"question_id"`
	EpisodeID             string           `json:"episode_id"`
	ScopePin              string           `json:"scope_pin"`
	ViewDigest            string           `json:"view_digest"`
	AuthorizedEvidenceIDs []string         `json:"authorized_evidence_ids"`
	Answer                string           `json:"answer"`
	AbstentionReason      AbstentionReason `json:"abstention_reason,omitempty"`
	Citations             []string         `json:"citations"`
	RetrievedBytes        int              `json:"retrieved_bytes"`
	CompletionTime        int64            `json:"completion_time"`
	Deadline              int64            `json:"deadline"`
}

func (a ViewAnswer) normalized() ViewAnswer {
	cp := a
	cp.AuthorizedEvidenceIDs = nonNilSlice(a.AuthorizedEvidenceIDs)
	cp.Citations = nonNilSlice(a.Citations)
	return cp
}

func (a ViewAnswer) normalizedAny() any { return a.normalized() }

// OnTime reports whether the answer finished at or before its deadline.
func (a ViewAnswer) OnTime() bool {
	return a.CompletionTime >= 0 && a.Deadline > 0 && a.CompletionTime <= a.Deadline
}

// Validate checks ViewAnswer scope pins, evidence/citation bounds, timing,
// and answer/abstention consistency.
func (a ViewAnswer) Validate() error {
	if !IsValidID(a.QuestionID) || !IsValidID(a.EpisodeID) || !IsValidID(a.ScopePin) {
		return fmt.Errorf("%w: invalid view answer identifier", ErrInvalidID)
	}
	if !IsValidSHA256(a.ViewDigest) {
		return fmt.Errorf("%w: invalid view_digest", ErrInvalidDigest)
	}
	if err := validateUniqueIDs(a.AuthorizedEvidenceIDs, 0, DefaultBudgets().MaxEvidenceIDs, "authorized_evidence_ids"); err != nil {
		return err
	}
	if err := validateUniqueIDs(a.Citations, 0, DefaultBudgets().MaxCitations, "citations"); err != nil {
		return err
	}
	if a.RetrievedBytes < 0 || a.CompletionTime < 0 || a.Deadline <= 0 {
		return fmt.Errorf("%w: invalid retrieved_bytes or timing", ErrInvalidContract)
	}
	if a.AbstentionReason == "" {
		if !IsValidAnswer(a.Answer) || a.Answer == Unknown {
			return fmt.Errorf("%w: non-abstaining answer %q must be a known scene/boolean token", ErrInvalidVocab, a.Answer)
		}
		return nil
	}
	if !a.AbstentionReason.Valid() {
		return fmt.Errorf("%w: invalid abstention_reason %q", ErrInvalidContract, a.AbstentionReason)
	}
	if a.AbstentionReason.IsFailureOrTimeout() {
		if a.Answer != "" && a.Answer != Unknown {
			return fmt.Errorf("%w: failure/timeout answer %q must be empty or unknown", ErrInvalidContract, a.Answer)
		}
		return nil
	}
	if a.Answer != Unknown {
		return fmt.Errorf("%w: abstaining answer %q must be %q", ErrInvalidContract, a.Answer, Unknown)
	}
	return nil
}

// CanonicalJSON validates a and returns its deterministic canonical JSON bytes.
func (a ViewAnswer) CanonicalJSON() ([]byte, error) { return CanonicalJSON(a) }

// Digest returns the lowercase 64-hex SHA-256 digest of a's CanonicalJSON.
func (a ViewAnswer) Digest() (string, error) { return CanonicalDigest(a) }

// CostLedger records bounded non-negative resource consumption for one Receipt.
type CostLedger struct {
	Calls         int `json:"calls"`
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	EvidenceReads int `json:"evidence_reads"`
	PeerBytes     int `json:"peer_bytes"`
	Retries       int `json:"retries"`
}

// Validate verifies all CostLedger counters are non-negative and within limits.
func (c CostLedger) Validate() error {
	caps := DefaultBudgets()
	if c.Calls < 0 || c.InputTokens < 0 || c.OutputTokens < 0 ||
		c.EvidenceReads < 0 || c.PeerBytes < 0 || c.Retries < 0 {
		return fmt.Errorf("%w: negative cost counter", ErrInvalidContract)
	}
	if c.Calls > caps.MaxCalls || c.InputTokens > caps.MaxInputTokens ||
		c.OutputTokens > caps.MaxOutputTokens || c.EvidenceReads > caps.MaxEvidenceIDs ||
		c.PeerBytes > caps.MaxPeerBytes || c.Retries > caps.MaxRetries {
		return fmt.Errorf("%w: cost counter exceeds manifest budget", ErrBudgetExceeded)
	}
	return nil
}

// Receipt is Contract 6: immutable execution receipt committing to event lineage,
// generation, timing, cost, policy digest, and input/output digests.
type Receipt struct {
	Schema         string        `json:"schema"`
	TrialID        string        `json:"trial_id"`
	BranchID       string        `json:"branch_id"`
	EventID        string        `json:"event_id"`
	ParentEventID  string        `json:"parent_event_id,omitempty"`
	Actor          string        `json:"actor"`
	Slot           SlotID        `json:"slot"`
	Generation     uint64        `json:"generation"`
	Sequence       uint64        `json:"sequence"`
	LogicalTime    int64         `json:"logical_time"`
	ObservedTimeMS int64         `json:"observed_time_ms"`
	Status         ReceiptStatus `json:"status"`
	OriginKind     OriginKind    `json:"origin_kind"`
	Cost           CostLedger    `json:"cost"`
	PolicyDigest   string        `json:"policy_digest"`
	InputDigest    string        `json:"input_digest"`
	OutputDigest   string        `json:"output_digest,omitempty"`
}

func (r Receipt) normalizedAny() any { return r }

// Validate checks Receipt schema, IDs, generation, timing, cost, and digests.
func (r Receipt) Validate() error {
	if r.Schema != ReceiptSchema {
		return fmt.Errorf("%w: unexpected receipt schema %q", ErrInvalidContract, r.Schema)
	}
	for _, id := range []string{r.TrialID, r.BranchID, r.EventID, r.Actor} {
		if !IsValidID(id) {
			return fmt.Errorf("%w: invalid receipt id %q", ErrInvalidID, id)
		}
	}
	if r.ParentEventID != "" {
		if !IsValidID(r.ParentEventID) || r.ParentEventID == r.EventID {
			return fmt.Errorf("%w: invalid parent_event_id %q", ErrInvalidID, r.ParentEventID)
		}
	}
	if !r.Slot.Valid() || !r.Status.Valid() || !r.OriginKind.Valid() {
		return fmt.Errorf("%w: invalid receipt slot/status/origin", ErrInvalidContract)
	}
	if r.Generation < 1 {
		return fmt.Errorf("%w: generation must be >= 1", ErrInvalidContract)
	}
	if r.LogicalTime < 0 || r.ObservedTimeMS < 0 {
		return fmt.Errorf("%w: negative receipt time", ErrInvalidContract)
	}
	if err := r.Cost.Validate(); err != nil {
		return err
	}
	if !IsValidSHA256(r.PolicyDigest) || !IsValidSHA256(r.InputDigest) {
		return fmt.Errorf("%w: invalid policy or input digest", ErrInvalidDigest)
	}
	switch r.Status {
	case ReceiptOK, ReceiptAbstained, ReceiptRetracted:
		if !IsValidSHA256(r.OutputDigest) {
			return fmt.Errorf("%w: status %q requires valid output_digest", ErrInvalidDigest, r.Status)
		}
	default:
		if r.OutputDigest != "" && !IsValidSHA256(r.OutputDigest) {
			return fmt.Errorf("%w: invalid output_digest", ErrInvalidDigest)
		}
	}
	return nil
}

// CanonicalJSON validates r and returns its deterministic canonical JSON bytes.
func (r Receipt) CanonicalJSON() ([]byte, error) { return CanonicalJSON(r) }

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r Receipt) Digest() (string, error) { return CanonicalDigest(r) }

// CorruptedObservation records evaluator-only corrupted fields for one observation.
type CorruptedObservation struct {
	ObservationID string          `json:"observation_id"`
	Fields        []EstimateField `json:"fields"`
}

// Validate checks CorruptedObservation bounds and uniqueness.
func (c CorruptedObservation) Validate() error {
	if !IsValidID(c.ObservationID) {
		return fmt.Errorf("%w: invalid observation_id %q", ErrInvalidID, c.ObservationID)
	}
	if len(c.Fields) == 0 || len(c.Fields) > 5 {
		return fmt.Errorf("%w: invalid corrupted field count %d", ErrInvalidContract, len(c.Fields))
	}
	seen := make(map[EstimateField]struct{}, len(c.Fields))
	for _, f := range c.Fields {
		if !f.Valid() {
			return fmt.Errorf("%w: invalid corrupted field %q", ErrInvalidVocab, f)
		}
		if _, dup := seen[f]; dup {
			return fmt.Errorf("%w: duplicate corrupted field %q", ErrInvalidContract, f)
		}
		seen[f] = struct{}{}
	}
	return nil
}

// HiddenCause records an evaluator-only latent common cause affecting observations.
type HiddenCause struct {
	CauseID              string   `json:"cause_id"`
	Kind                 string   `json:"kind"`
	AffectedObservations []string `json:"affected_observations"`
}

// Validate checks HiddenCause identifiers and affected observation list.
func (h HiddenCause) Validate() error {
	if !IsValidID(h.CauseID) || !IsValidID(h.Kind) {
		return fmt.Errorf("%w: invalid hidden cause id/kind", ErrInvalidID)
	}
	return validateUniqueIDs(h.AffectedObservations, 1, DefaultBudgets().MaxObservations, "affected_observations")
}

// FaultTruth captures the evaluator-only damage, corruption, and hidden causes.
type FaultTruth struct {
	NoiseRegime           NoiseRegime            `json:"noise_regime"`
	OfflineSlots          []SlotID               `json:"offline_slots"`
	CorruptedObservations []CorruptedObservation `json:"corrupted_observations"`
	HiddenCauses          []HiddenCause          `json:"hidden_causes"`
}

func (f FaultTruth) normalized() FaultTruth {
	cp := f
	cp.OfflineSlots = nonNilSlice(f.OfflineSlots)
	cp.CorruptedObservations = nonNilSlice(f.CorruptedObservations)
	for i := range cp.CorruptedObservations {
		cp.CorruptedObservations[i].Fields = nonNilSlice(cp.CorruptedObservations[i].Fields)
	}
	cp.HiddenCauses = nonNilSlice(f.HiddenCauses)
	for i := range cp.HiddenCauses {
		cp.HiddenCauses[i].AffectedObservations = nonNilSlice(cp.HiddenCauses[i].AffectedObservations)
	}
	return cp
}

// Validate checks FaultTruth enums, slot bounds, corruptions, and hidden causes.
func (f FaultTruth) Validate() error {
	if !f.NoiseRegime.Valid() {
		return fmt.Errorf("%w: invalid noise_regime %q", ErrInvalidContract, f.NoiseRegime)
	}
	if len(f.OfflineSlots) > DefaultBudgets().MaxSlots {
		return fmt.Errorf("%w: offline_slots exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxSlots)
	}
	seenSlots := make(map[SlotID]struct{}, len(f.OfflineSlots))
	for _, s := range f.OfflineSlots {
		if !s.Valid() {
			return fmt.Errorf("%w: invalid offline slot %q", ErrInvalidContract, s)
		}
		if _, dup := seenSlots[s]; dup {
			return fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidContract, s)
		}
		seenSlots[s] = struct{}{}
	}
	if len(f.CorruptedObservations) > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: corrupted_observations exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxObservations)
	}
	seenObs := make(map[string]struct{}, len(f.CorruptedObservations))
	for _, co := range f.CorruptedObservations {
		if err := co.Validate(); err != nil {
			return err
		}
		if _, dup := seenObs[co.ObservationID]; dup {
			return fmt.Errorf("%w: duplicate corrupted observation %q", ErrInvalidContract, co.ObservationID)
		}
		seenObs[co.ObservationID] = struct{}{}
	}
	if len(f.HiddenCauses) > DefaultBudgets().MaxObservations {
		return fmt.Errorf("%w: hidden_causes exceeds %d", ErrBudgetExceeded, DefaultBudgets().MaxObservations)
	}
	seenCauses := make(map[string]struct{}, len(f.HiddenCauses))
	for _, hc := range f.HiddenCauses {
		if err := hc.Validate(); err != nil {
			return err
		}
		if _, dup := seenCauses[hc.CauseID]; dup {
			return fmt.Errorf("%w: duplicate hidden cause %q", ErrInvalidContract, hc.CauseID)
		}
		seenCauses[hc.CauseID] = struct{}{}
	}
	return nil
}

// Resolution is Contract 7: evaluator-only ground truth, acceptable support sets,
// and sealed fault truth. Workers and readers must never receive Resolution.
type Resolution struct {
	Schema                string     `json:"schema"`
	EpisodeID             string     `json:"episode_id"`
	QuestionID            string     `json:"question_id"`
	Split                 WorldSplit `json:"split"`
	AnswerableIntact      bool       `json:"answerable_intact"`
	ExpectedValue         string     `json:"expected_value"`
	AcceptableSupportSets [][]string `json:"acceptable_support_sets"`
	FaultTruth            FaultTruth `json:"fault_truth"`
	SealedAt              int64      `json:"sealed_at"`
}

func (r Resolution) normalized() Resolution {
	cp := r
	if r.AcceptableSupportSets == nil {
		cp.AcceptableSupportSets = [][]string{}
	} else {
		cp.AcceptableSupportSets = make([][]string, len(r.AcceptableSupportSets))
		for i, set := range r.AcceptableSupportSets {
			cp.AcceptableSupportSets[i] = nonNilSlice(set)
		}
	}
	cp.FaultTruth = r.FaultTruth.normalized()
	return cp
}

func (r Resolution) normalizedAny() any { return r.normalized() }

// Validate checks Resolution schema, answerability invariants, support sets, and FaultTruth.
func (r Resolution) Validate() error {
	if r.Schema != ResolutionSchema {
		return fmt.Errorf("%w: unexpected resolution schema %q", ErrInvalidContract, r.Schema)
	}
	if !IsValidID(r.EpisodeID) || !IsValidID(r.QuestionID) {
		return fmt.Errorf("%w: invalid resolution identifier", ErrInvalidID)
	}
	if !r.Split.Valid() {
		return fmt.Errorf("%w: invalid split %q", ErrInvalidSplit, r.Split)
	}
	if !IsValidAnswer(r.ExpectedValue) {
		return fmt.Errorf("%w: invalid expected_value %q", ErrInvalidVocab, r.ExpectedValue)
	}
	if !r.AnswerableIntact {
		if r.ExpectedValue != Unknown {
			return fmt.Errorf("%w: unanswerable probe must expect %q", ErrInvalidContract, Unknown)
		}
		if len(r.AcceptableSupportSets) != 0 {
			return fmt.Errorf("%w: unanswerable probe must have empty support sets", ErrInvalidContract)
		}
	} else {
		if r.ExpectedValue == Unknown {
			return fmt.Errorf("%w: answerable probe cannot expect %q", ErrInvalidContract, Unknown)
		}
		if len(r.AcceptableSupportSets) == 0 || len(r.AcceptableSupportSets) > DefaultBudgets().MaxSupportSets {
			return fmt.Errorf("%w: acceptable_support_sets count %d outside [1..%d]", ErrBudgetExceeded, len(r.AcceptableSupportSets), DefaultBudgets().MaxSupportSets)
		}
		for i, set := range r.AcceptableSupportSets {
			if err := validateUniqueIDs(set, 1, DefaultBudgets().MaxSourceRefs, fmt.Sprintf("acceptable_support_sets[%d]", i)); err != nil {
				return err
			}
		}
	}
	if r.SealedAt < 0 {
		return fmt.Errorf("%w: negative sealed_at", ErrInvalidContract)
	}
	return r.FaultTruth.Validate()
}

// CanonicalJSON validates r and returns its deterministic canonical JSON bytes.
func (r Resolution) CanonicalJSON() ([]byte, error) { return CanonicalJSON(r) }

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r Resolution) Digest() (string, error) { return CanonicalDigest(r) }

// PracticeOutcome is the separate learning-eligible record containing only
// independently verified SplitPractice outcomes (never confirmation/selection/
// replication evaluations, forecasts, or transcripts).
type PracticeOutcome struct {
	Schema                 string          `json:"schema"`
	OutcomeID              string          `json:"outcome_id"`
	EpisodeID              string          `json:"episode_id"`
	QuestionID             string          `json:"question_id"`
	Split                  WorldSplit      `json:"split"`
	Verified               bool            `json:"verified"`
	EvaluatorReceiptDigest string          `json:"evaluator_receipt_digest"`
	ControlMask            ControlMask     `json:"control_mask"`
	ReviewMode             ReviewMode      `json:"review_mode"`
	ConsultedEdges         []ChallengeEdge `json:"consulted_edges"`
	FailureCategory        FailureCategory `json:"failure_category"`
	Useful                 bool            `json:"useful"`
	Correct                bool            `json:"correct"`
	Supported              bool            `json:"supported"`
	OnTime                 bool            `json:"on_time"`
	Abstained              bool            `json:"abstained"`
	ScopeLimitation        string          `json:"scope_limitation"`
	RecordedAt             int64           `json:"recorded_at"`
}

func (o PracticeOutcome) normalized() PracticeOutcome {
	cp := o
	cp.ConsultedEdges = nonNilSlice(o.ConsultedEdges)
	return cp
}

func (o PracticeOutcome) normalizedAny() any { return o.normalized() }

// Validate enforces practice-split isolation, independent verification, outcome
// consistency, and bounded non-transcript labels.
func (o PracticeOutcome) Validate() error {
	if o.Schema != PracticeOutcomeSchema {
		return fmt.Errorf("%w: unexpected practice outcome schema %q", ErrInvalidContract, o.Schema)
	}
	if !IsValidID(o.OutcomeID) || !IsValidID(o.EpisodeID) || !IsValidID(o.QuestionID) {
		return fmt.Errorf("%w: invalid practice outcome identifier", ErrInvalidID)
	}
	if o.Split != SplitPractice {
		return fmt.Errorf("%w: practice outcome requires split %q, got %q", ErrInvalidSplit, SplitPractice, o.Split)
	}
	if !o.Verified {
		return fmt.Errorf("%w: practice outcome must be independently verified", ErrUnverifiedOutcome)
	}
	if !IsValidSHA256(o.EvaluatorReceiptDigest) {
		return fmt.Errorf("%w: invalid evaluator_receipt_digest", ErrInvalidDigest)
	}
	if !o.ReviewMode.Valid() || !o.FailureCategory.Valid() {
		return fmt.Errorf("%w: invalid review_mode or failure_category", ErrInvalidContract)
	}
	if err := validateChallengeEdges(o.ConsultedEdges, o.ControlMask, o.ReviewMode); err != nil {
		return err
	}
	if o.Useful && (!o.Correct || !o.Supported || !o.OnTime || o.Abstained || o.FailureCategory != FailureNone) {
		return fmt.Errorf("%w: useful practice outcome contradicts component flags or failure_category", ErrInvalidContract)
	}
	if !IsValidLabel(o.ScopeLimitation) || containsHiddenMarker(o.ScopeLimitation) {
		return fmt.Errorf("%w: invalid scope_limitation", ErrInvalidContract)
	}
	if o.RecordedAt < 0 {
		return fmt.Errorf("%w: negative recorded_at", ErrInvalidContract)
	}
	return nil
}

// CanonicalJSON validates o and returns its deterministic canonical JSON bytes.
func (o PracticeOutcome) CanonicalJSON() ([]byte, error) { return CanonicalJSON(o) }

// Digest returns the lowercase 64-hex SHA-256 digest of o's CanonicalJSON.
func (o PracticeOutcome) Digest() (string, error) { return CanonicalDigest(o) }

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func validateUniqueIDs(ids []string, minLen, maxLen int, field string) error {
	if len(ids) < minLen || len(ids) > maxLen {
		return fmt.Errorf("%w: %s count %d outside [%d..%d]", ErrBudgetExceeded, field, len(ids), minLen, maxLen)
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !IsValidID(id) {
			return fmt.Errorf("%w: invalid id %q in %s", ErrInvalidID, id, field)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%w: duplicate id %q in %s", ErrInvalidContract, id, field)
		}
		seen[id] = struct{}{}
	}
	return nil
}
