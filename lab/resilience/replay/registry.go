package replay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/depth"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/lateral"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/noise"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/viewpoint"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const defaultReplyDeadline int64 = 500

// ErrOfflineModelInvoked reports an attempted live or non-replay model call
// while offline re-grading or replay-only enforcement is active.
var ErrOfflineModelInvoked = fmt.Errorf("replay: model invocation disabled in offline mode: %w", model.ErrModelDisabled)

// SwitchAdapterConfig configures deterministic wiring of real D, N, L, and C
// control checks into control/router.SwitchRegistry.
type SwitchAdapterConfig struct {
	ControlMask                  *spec.ControlMask
	EvaluationTime               int64
	ReplyDeadline                int64
	StrictDependencies           bool
	RequireExplicitTransform     bool
	PeerDiagnosisForMissingField bool
	NoiseConfig                  noise.Config
	WithheldPeerChallengeIDs     map[string]bool
	ChallengeEdges               []spec.ChallengeEdge
}

// AdapterOption customizes SwitchAdapterConfig.
type AdapterOption func(*SwitchAdapterConfig)

// WithControlMask supplies the active condition's ControlMask so L knows
// whether ThreeSixty alignment is active alongside Lateral. Empty/singleton
// conditions remain symmetric across ReviewPrivate and ReviewOverlapping.
func WithControlMask(mask spec.ControlMask) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		m := mask
		cfg.ControlMask = &m
	}
}

// WithEvaluationTime fixes the deterministic clock tick passed to D, L, and C.
func WithEvaluationTime(t int64) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.EvaluationTime = t
	}
}

// WithReplyDeadline fixes a positive ReplyDeadline for emitted challenges.
func WithReplyDeadline(d int64) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.ReplyDeadline = d
	}
}

// WithStrictDependencies enables strict parent/device/service checks on L and C.
func WithStrictDependencies(strict bool) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.StrictDependencies = strict
	}
}

// WithRequireExplicitTransform requires explicit transform_lineage tokens in C.
func WithRequireExplicitTransform(req bool) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.RequireExplicitTransform = req
	}
}

// WithPeerDiagnosisForMissingFields gates C's unilateral repair of Unknown
// primary fields on Pass-2 peer receipt of D's ReasonMissingDependency targeting
// that field. Known-field mirror contradictions remain repairable by {C} alone.
func WithPeerDiagnosisForMissingFields(enabled bool) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.PeerDiagnosisForMissingField = enabled
	}
}

// WithNoiseConfig overrides the noise.Config passed to Switch N.
func WithNoiseConfig(nc noise.Config) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.NoiseConfig = nc
	}
}

// WithWithheldPeerChallenges withholds delivery of specific Pass-1 ChallengeIDs
// when peers run Pass 2 (used for causal withholding counterfactuals).
func WithWithheldPeerChallenges(ids ...string) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		if cfg.WithheldPeerChallengeIDs == nil {
			cfg.WithheldPeerChallengeIDs = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			if id != "" {
				cfg.WithheldPeerChallengeIDs[id] = true
			}
		}
	}
}

// WithChallengeEdges restricts the directed edges declared to L/N/C adapters.
func WithChallengeEdges(edges ...spec.ChallengeEdge) AdapterOption {
	return func(cfg *SwitchAdapterConfig) {
		cfg.ChallengeEdges = slices.Clone(edges)
	}
}

func buildAdapterConfig(opts ...AdapterOption) SwitchAdapterConfig {
	cfg := SwitchAdapterConfig{
		ReplyDeadline: defaultReplyDeadline,
		NoiseConfig:   noise.DefaultConfig(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.ReplyDeadline <= 0 {
		cfg.ReplyDeadline = defaultReplyDeadline
	}
	return cfg
}

// NewSwitchRegistry builds a deterministic router.SwitchRegistry backed by the
// real control/depth, control/noise, control/lateral, and control/viewpoint
// implementations without inspecting ReviewMode inside switch handlers.
func NewSwitchRegistry(opts ...AdapterOption) (*router.SwitchRegistry, error) {
	cfg := buildAdapterConfig(opts...)
	reg := router.NewRegistry()

	if err := reg.RegisterFunc(spec.SwitchDepth, func(req router.CheckRequest) ([]spec.Challenge, error) {
		return evalDepthCheck(cfg, req)
	}); err != nil {
		return nil, err
	}
	if err := reg.RegisterFunc(spec.SwitchNoise, func(req router.CheckRequest) ([]spec.Challenge, error) {
		return evalNoiseCheck(cfg, req)
	}); err != nil {
		return nil, err
	}
	if err := reg.RegisterFunc(spec.SwitchLateral, func(req router.CheckRequest) ([]spec.Challenge, error) {
		return evalLateralCheck(cfg, req)
	}); err != nil {
		return nil, err
	}
	if err := reg.RegisterFunc(spec.SwitchThreeSixty, func(req router.CheckRequest) ([]spec.Challenge, error) {
		return evalViewpointCheck(cfg, req)
	}); err != nil {
		return nil, err
	}
	return reg, nil
}

// NewConfiguredRouter creates a router.Router backed by NewSwitchRegistry(opts...).
func NewConfiguredRouter(opts ...AdapterOption) (*router.Router, error) {
	reg, err := NewSwitchRegistry(opts...)
	if err != nil {
		return nil, err
	}
	return router.NewRouter(reg)
}

func evalDepthCheck(cfg SwitchAdapterConfig, req router.CheckRequest) ([]spec.Challenge, error) {
	est := req.Primary
	if est == nil {
		est = req.Alternate
	}
	if est == nil {
		return nil, nil
	}

	budgets := effectiveBudgets(req.Budgets)
	remRounds := passRemainingRounds(req.Pass)
	peers := filterWithheldPeers(cfg.WithheldPeerChallengeIDs, req.PeerChallenges)
	mask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}

	res, err := depth.Evaluate(depth.Input{
		ControlMask:     &mask,
		ReviewMode:      spec.ReviewOverlapping,
		Pass:            int(req.Pass),
		Estimate:        est.WithSyncedUnknowns(),
		Observations:    req.Observations,
		PeerChallenges:  peers,
		EvaluationTime:  cfg.EvaluationTime,
		RemainingRounds: &remRounds,
		ReplyDeadline:   cfg.ReplyDeadline,
		MaxChallenges:   budgets.MaxChallengesPerCheck,
		DefectsOnly:     req.Pass == router.Pass1 || len(peers) == 0,
	})
	if err != nil {
		return nil, fmt.Errorf("depth check turn %d pass %d: %w", req.Turn, req.Pass, err)
	}
	return normalizePassChallenges(req.Pass, res.Challenges, budgets, remRounds, cfg.ReplyDeadline), nil
}

func evalNoiseCheck(cfg SwitchAdapterConfig, req router.CheckRequest) ([]spec.Challenge, error) {
	ests, role := chronologicalEstimates(req)
	if len(ests) == 0 {
		return nil, nil
	}

	budgets := effectiveBudgets(req.Budgets)
	remRounds := passRemainingRounds(req.Pass)
	peers := filterWithheldPeers(cfg.WithheldPeerChallengeIDs, req.PeerChallenges)

	nc := cfg.NoiseConfig
	if nc.MaxTurnSpan == 0 {
		nc.MaxTurnSpan = noise.DefaultMaxTurnSpan
	}
	if nc.MaxFlickerMs == 0 {
		nc.MaxFlickerMs = noise.DefaultMaxFlickerMs
	}
	if nc.FlickerReason == "" {
		nc.FlickerReason = spec.ReasonFlickerRepair
	}
	nc.Fields = slices.Clone(nc.Fields)
	nc.Roles = slices.Clone(nc.Roles)
	if role == spec.RoleAlternate && len(nc.Roles) == 0 {
		nc.Roles = []spec.EstimateRole{spec.RoleAlternate}
	}
	nc.MaxChallenges = budgets.MaxChallengesPerCheck
	nc.RemainingRounds = remRounds
	nc.ReplyDeadline = cfg.ReplyDeadline

	mask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	res, err := noise.Evaluate(noise.Request{
		EpisodeID:      req.EpisodeID,
		Mask:           mask,
		ReviewMode:     spec.ReviewOverlapping,
		ChallengeEdges: peerEdgesTo(cfg.ChallengeEdges, spec.SwitchNoise),
		Observations:   req.Observations,
		Estimates:      ests,
		PeerChallenges: peers,
		Budgets:        budgets,
		Config:         nc,
	})
	if err != nil {
		return nil, fmt.Errorf("noise check turn %d pass %d: %w", req.Turn, req.Pass, err)
	}
	targetChals := filterChallengesForTurnRevisions(res.Challenges, req.Primary, req.Alternate)
	return normalizePassChallenges(req.Pass, targetChals, budgets, remRounds, cfg.ReplyDeadline), nil
}

func evalLateralCheck(cfg SwitchAdapterConfig, req router.CheckRequest) ([]spec.Challenge, error) {
	if req.Primary == nil {
		return nil, nil
	}

	budgets := effectiveBudgets(req.Budgets)
	remRounds := passRemainingRounds(req.Pass)
	peers := filterWithheldPeers(cfg.WithheldPeerChallengeIDs, req.PeerChallenges)

	threeSixty := hasMirroredPeerChallenge(peers) && (cfg.ControlMask == nil || cfg.ControlMask.ThreeSixty)
	mask := spec.ControlMask{
		Depth:      true,
		Noise:      true,
		Lateral:    true,
		ThreeSixty: threeSixty,
	}
	lateralPeers := filterPeersByMask(peers, mask)
	plan := syntheticCheckPlan(req.EpisodeID, mask, peerEdgesForMask(cfg.ChallengeEdges, mask), budgets)

	res, err := lateral.Evaluate(lateral.Input{
		Plan:               plan,
		Observations:       req.Observations,
		Primary:            req.Primary.WithSyncedUnknowns(),
		Alternate:          cloneSyncedPtr(req.Alternate),
		PeerMessages:       lateralPeers,
		EvalTime:           cfg.EvaluationTime,
		ReplyDeadline:      cfg.ReplyDeadline,
		RemainingRounds:    remRounds,
		StrictDependencies: cfg.StrictDependencies,
	})
	if err != nil {
		return nil, fmt.Errorf("lateral check turn %d pass %d: %w", req.Turn, req.Pass, err)
	}
	chals := res.Challenges
	if req.Pass == router.Pass1 {
		chals = dropChallengeReason(chals, spec.ReasonCorroboration)
	}
	return normalizePassChallenges(req.Pass, chals, budgets, remRounds, cfg.ReplyDeadline), nil
}

func evalViewpointCheck(cfg SwitchAdapterConfig, req router.CheckRequest) ([]spec.Challenge, error) {
	if req.Primary == nil && req.Alternate == nil {
		return nil, nil
	}

	budgets := effectiveBudgets(req.Budgets)
	remRounds := passRemainingRounds(req.Pass)
	peers := filterWithheldPeers(cfg.WithheldPeerChallengeIDs, req.PeerChallenges)

	mask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	edges := peerEdgesForMask(cfg.ChallengeEdges, mask)
	plan := syntheticCheckPlan(req.EpisodeID, mask, edges, budgets)
	primaryPtr := cloneSyncedPtr(req.Primary)

	res, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:                     &plan,
		ControlMask:              &mask,
		ReviewMode:               spec.ReviewOverlapping,
		ChallengeEdges:           edges,
		Pass:                     int(req.Pass),
		EpisodeID:                req.EpisodeID,
		Turn:                     req.Turn,
		Primary:                  primaryPtr,
		Alternate:                cloneSyncedPtr(req.Alternate),
		PriorPrimary:             cloneSyncedSlice(req.PriorPrimary),
		PriorAlternate:           cloneSyncedSlice(req.PriorAlternate),
		Observations:             req.Observations,
		PeerChallenges:           peers,
		SelfChallenges:           req.SelfChallenges,
		EvaluationTime:           cfg.EvaluationTime,
		RemainingRounds:          &remRounds,
		ReplyDeadline:            cfg.ReplyDeadline,
		MaxChallenges:            budgets.MaxChallengesPerCheck,
		StrictDependencies:       cfg.StrictDependencies,
		RequireExplicitTransform: cfg.RequireExplicitTransform,
		Budgets:                  &budgets,
	})
	if err != nil {
		return nil, fmt.Errorf("viewpoint check turn %d pass %d: %w", req.Turn, req.Pass, err)
	}

	filtered := res.Challenges
	if cfg.PeerDiagnosisForMissingField && primaryPtr != nil {
		kept := make([]spec.Challenge, 0, len(filtered))
		for _, ch := range filtered {
			if ch.ReasonCode == spec.ReasonMirroredFrame &&
				primaryFieldIsUnknown(primaryPtr, ch.TargetField) &&
				!hasPeerReasonForField(peers, primaryPtr.RevisionID, ch.TargetField, spec.ReasonMissingDependency) {
				continue
			}
			kept = append(kept, ch)
		}
		filtered = kept
	}
	return normalizePassChallenges(req.Pass, filtered, budgets, remRounds, cfg.ReplyDeadline), nil
}

func syntheticCheckPlan(episodeID string, mask spec.ControlMask, edges []spec.ChallengeEdge, budgets spec.BudgetLimits) spec.RunPlan {
	plan := spec.ReferenceSampleEpisode().Plan
	if episodeID != "" {
		plan.PlanID = "plan-" + episodeID
		plan.WorldID = "world-" + episodeID
	}
	plan.ControlMask = mask
	plan.ReviewMode = spec.ReviewOverlapping
	plan.ChallengeEdges = edges
	plan.Budgets = budgets
	return plan
}

func effectiveBudgets(b spec.BudgetLimits) spec.BudgetLimits {
	if b.MaxChallengesPerCheck <= 0 {
		return spec.DefaultBudgets()
	}
	return b
}

func passRemainingRounds(pass router.CheckPass) int {
	if pass == router.Pass2 {
		return 0
	}
	return 1
}

func peerEdgesTo(configured []spec.ChallengeEdge, target spec.SwitchRole) []spec.ChallengeEdge {
	if len(configured) > 0 {
		var out []spec.ChallengeEdge
		for _, e := range configured {
			if e.To == target {
				out = append(out, e)
			}
		}
		return out
	}
	roles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	var out []spec.ChallengeEdge
	for _, from := range roles {
		if from != target {
			out = append(out, spec.ChallengeEdge{From: from, To: target})
		}
	}
	return out
}

func peerEdgesForMask(configured []spec.ChallengeEdge, mask spec.ControlMask) []spec.ChallengeEdge {
	if len(configured) > 0 {
		var out []spec.ChallengeEdge
		for _, e := range configured {
			if mask.Has(e.From) && mask.Has(e.To) {
				out = append(out, e)
			}
		}
		return out
	}
	roles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	var out []spec.ChallengeEdge
	for _, from := range roles {
		if !mask.Has(from) {
			continue
		}
		for _, to := range roles {
			if from != to && mask.Has(to) {
				out = append(out, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}
	return out
}

func filterWithheldPeers(withheld map[string]bool, peers []spec.Challenge) []spec.Challenge {
	if len(peers) == 0 || len(withheld) == 0 {
		return peers
	}
	out := make([]spec.Challenge, 0, len(peers))
	for _, ch := range peers {
		if !withheld[ch.ChallengeID] {
			out = append(out, ch)
		}
	}
	return out
}

func normalizePassChallenges(pass router.CheckPass, in []spec.Challenge, budgets spec.BudgetLimits, remRounds int, deadline int64) []spec.Challenge {
	if len(in) == 0 {
		return nil
	}
	limit := budgets.MaxChallengesPerCheck
	if limit > 0 && len(in) > limit {
		in = in[:limit]
	}
	// Reserve enough peer-byte headroom for 3 incoming peers + 1 outbound batch
	// within budgets.MaxPeerBytes (typically 4096 bytes).
	maxBatchBytes := budgets.MaxPeerBytes / 4
	out := make([]spec.Challenge, 0, len(in))
	usedBytes := 0
	for _, ch := range in {
		if pass == router.Pass2 {
			if !strings.HasSuffix(ch.ChallengeID, "-p2") {
				ch.ChallengeID = ch.ChallengeID + "-p2"
			}
			ch.RemainingRounds = 0
		} else if ch.RemainingRounds < 0 {
			ch.RemainingRounds = remRounds
		}
		if ch.ReplyDeadline <= 0 {
			ch.ReplyDeadline = deadline
		}
		ch.SupportingRefs = slices.Clone(ch.SupportingRefs)
		ch.ConflictingRefs = slices.Clone(ch.ConflictingRefs)
		if maxBatchBytes > 0 {
			if raw, err := ch.CanonicalJSON(); err == nil {
				if usedBytes+len(raw) > maxBatchBytes && len(out) > 0 {
					break
				}
				usedBytes += len(raw)
			}
		}
		out = append(out, ch)
	}
	return out
}

func filterChallengesForTurnRevisions(in []spec.Challenge, prim, alt *spec.Estimate) []spec.Challenge {
	if len(in) == 0 {
		return nil
	}
	var out []spec.Challenge
	for _, ch := range in {
		if (prim != nil && ch.TargetRevisionID == prim.RevisionID) ||
			(alt != nil && ch.TargetRevisionID == alt.RevisionID) {
			out = append(out, ch)
		}
	}
	return out
}

func dropChallengeReason(in []spec.Challenge, reason spec.ChallengeReason) []spec.Challenge {
	if len(in) == 0 {
		return nil
	}
	var out []spec.Challenge
	for _, ch := range in {
		if ch.ReasonCode != reason {
			out = append(out, ch)
		}
	}
	return out
}

func chronologicalEstimates(req router.CheckRequest) ([]spec.Estimate, spec.EstimateRole) {
	role := spec.RolePrimary
	priors := req.PriorPrimary
	cur := req.Primary
	if cur == nil && req.Alternate != nil {
		role = spec.RoleAlternate
		priors = req.PriorAlternate
		cur = req.Alternate
	}
	if cur == nil {
		return nil, role
	}

	seen := make(map[string]bool, len(priors)+1)
	out := make([]spec.Estimate, 0, len(priors)+1)
	for _, e := range priors {
		if e.Validate() != nil || seen[e.RevisionID] {
			continue
		}
		seen[e.RevisionID] = true
		out = append(out, e.WithSyncedUnknowns())
	}
	if !seen[cur.RevisionID] {
		out = append(out, cur.WithSyncedUnknowns())
	}
	slices.SortStableFunc(out, func(a, b spec.Estimate) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RevisionID, b.RevisionID)
	})
	return out, role
}

func cloneSyncedPtr(e *spec.Estimate) *spec.Estimate {
	if e == nil {
		return nil
	}
	c := e.WithSyncedUnknowns()
	c.SourceRefs = slices.Clone(e.SourceRefs)
	return &c
}

func cloneSyncedSlice(in []spec.Estimate) []spec.Estimate {
	if len(in) == 0 {
		return nil
	}
	out := make([]spec.Estimate, len(in))
	for i, e := range in {
		out[i] = e.WithSyncedUnknowns()
		out[i].SourceRefs = slices.Clone(e.SourceRefs)
	}
	return out
}

func hasMirroredPeerChallenge(peers []spec.Challenge) bool {
	for _, ch := range peers {
		if ch.SourceCheck == spec.SwitchThreeSixty && ch.ReasonCode == spec.ReasonMirroredFrame {
			return true
		}
	}
	return false
}

func filterPeersByMask(peers []spec.Challenge, mask spec.ControlMask) []spec.Challenge {
	if len(peers) == 0 {
		return nil
	}
	var out []spec.Challenge
	for _, ch := range peers {
		if mask.Has(ch.SourceCheck) {
			out = append(out, ch)
		}
	}
	return out
}

func primaryFieldIsUnknown(prim *spec.Estimate, field spec.EstimateField) bool {
	if prim == nil {
		return false
	}
	switch field {
	case spec.FieldObject:
		return prim.Object == spec.Unknown || prim.Unknowns.Object
	case spec.FieldColor:
		return prim.Color == spec.Unknown || prim.Unknowns.Color
	case spec.FieldHorizontal:
		return prim.Horizontal == spec.Unknown || prim.Unknowns.Horizontal
	case spec.FieldVertical:
		return prim.Vertical == spec.Unknown || prim.Unknowns.Vertical
	case spec.FieldAction:
		return prim.Action == spec.Unknown || prim.Unknowns.Action
	default:
		return false
	}
}

func hasPeerReasonForField(peers []spec.Challenge, revID string, field spec.EstimateField, reason spec.ChallengeReason) bool {
	for _, ch := range peers {
		if ch.ReasonCode == reason && ch.TargetField == field && (revID == "" || ch.TargetRevisionID == revID) {
			return true
		}
	}
	return false
}

// DisabledModelInvoker always fails closed with ErrOfflineModelInvoked while
// recording any attempted Invocation for audit verification.
type DisabledModelInvoker struct {
	mu    sync.Mutex
	Calls []model.Invocation
}

// Invoke rejects every call with ErrOfflineModelInvoked.
func (d *DisabledModelInvoker) Invoke(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
	d.mu.Lock()
	d.Calls = append(d.Calls, inv.Clone())
	d.mu.Unlock()
	return model.AttestedReply{}, ErrOfflineModelInvoked
}

// CallCount reports how many forbidden invocations were attempted.
func (d *DisabledModelInvoker) CallCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.Calls)
}

// OfflineModelGuard enforces offline-only execution during re-grading and
// archived replay. When ModelAccessDisabled is true, any supplied or attempted
// model invocation fails with model.ErrModelDisabled.
type OfflineModelGuard struct {
	ModelAccessDisabled bool
	Replay              *model.ReplayAdapter
	Audited             *model.AuditedInvoker
	Disabled            *DisabledModelInvoker
}

// NewDisabledModelGuard returns an OfflineModelGuard with all model access strictly disabled.
func NewDisabledModelGuard() *OfflineModelGuard {
	return &OfflineModelGuard{
		ModelAccessDisabled: true,
		Disabled:            &DisabledModelInvoker{},
	}
}

// NewReplayModelGuard wraps a verified *model.ReplayAdapter with AuditedInvoker
// enforcement so offline replay serves only attested cached records and rejects
// live/non-replay invokers.
func NewReplayModelGuard(adapter *model.ReplayAdapter) (*OfflineModelGuard, error) {
	if adapter == nil {
		return nil, fmt.Errorf("replay: nil ReplayAdapter: %w", model.ErrInvalidInvocation)
	}
	if err := adapter.VerifyArchive(); err != nil {
		return nil, fmt.Errorf("replay: verify replay archive: %w", err)
	}
	audited, err := model.NewAuditedInvoker(adapter.Card(), adapter, model.AuditPolicy{})
	if err != nil {
		return nil, fmt.Errorf("replay: audited replay invoker: %w", err)
	}
	return &OfflineModelGuard{
		ModelAccessDisabled: false,
		Replay:              adapter,
		Audited:             audited,
		Disabled:            &DisabledModelInvoker{},
	}, nil
}

// EnforceInvoker validates candidate against the offline guard.
//   - If ModelAccessDisabled is true: any non-nil candidate returns an error
//     wrapping model.ErrModelDisabled, and invoking the returned DisabledInvoker
//     also fails with model.ErrModelDisabled.
//   - If Replay is configured: only nil, Replay, or Audited are permitted; any
//     live/deterministic/non-replay ModelInvoker is rejected with model.ErrModelDisabled.
func (g *OfflineModelGuard) EnforceInvoker(candidate model.ModelInvoker) (model.ModelInvoker, error) {
	if g == nil || g.ModelAccessDisabled {
		if candidate != nil {
			// If caller explicitly passed a DisabledModelInvoker, let it fail at call site
			// OR fail immediately on live/non-disabled invokers.
			if _, ok := candidate.(*DisabledModelInvoker); ok {
				return candidate, nil
			}
			return nil, ErrOfflineModelInvoked
		}
		if g != nil && g.Disabled != nil {
			return g.Disabled, nil
		}
		return &DisabledModelInvoker{}, nil
	}

	if candidate == nil {
		return g.Audited, nil
	}
	switch v := candidate.(type) {
	case *model.ReplayAdapter:
		if v == g.Replay {
			return g.Audited, nil
		}
		if err := v.VerifyArchive(); err != nil {
			return nil, err
		}
		return v, nil
	case *model.AuditedInvoker:
		if v == g.Audited {
			return v, nil
		}
	}
	return nil, errors.Join(ErrOfflineModelInvoked, fmt.Errorf("rejected non-replay invoker %T", candidate))
}
