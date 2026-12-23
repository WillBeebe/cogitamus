package router

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// CheckPass identifies Pass 1 (private initial findings) or Pass 2 (peer
// exchange / self-revision before blinded resolution).
type CheckPass int

const (
	Pass1 CheckPass = 1
	Pass2 CheckPass = 2
)

// CheckRequest is the strictly blinded per-switch invocation input passed to a
// SwitchChecker in Pass 1 and Pass 2. It contains zero worker, model, treatment,
// fault, or answer-key labels.
type CheckRequest struct {
	EpisodeID      string             `json:"episode_id"`
	Turn           int                `json:"turn"`
	Pass           CheckPass          `json:"pass"`
	Role           spec.SwitchRole    `json:"role"`
	Observations   []spec.Observation `json:"observations"`
	Primary        *spec.Estimate     `json:"primary,omitempty"`
	Alternate      *spec.Estimate     `json:"alternate,omitempty"`
	PriorPrimary   []spec.Estimate    `json:"prior_primary,omitempty"`
	PriorAlternate []spec.Estimate    `json:"prior_alternate,omitempty"`
	SelfChallenges []spec.Challenge   `json:"self_challenges,omitempty"`
	PeerChallenges []spec.Challenge   `json:"peer_challenges,omitempty"`
	Budgets        spec.BudgetLimits  `json:"budgets"`
}

// SwitchChecker evaluates one control switch (D, N, L, or C) during Pass 1 and
// Pass 2 without importing sibling control/* packages inside router.
type SwitchChecker interface {
	Check(req CheckRequest) ([]spec.Challenge, error)
}

// SwitchHandler aliases SwitchChecker for registry callers.
type SwitchHandler = SwitchChecker

// CheckFunc adapts a pure function to the SwitchChecker interface.
type CheckFunc func(req CheckRequest) ([]spec.Challenge, error)

// Check invokes f(req).
func (f CheckFunc) Check(req CheckRequest) ([]spec.Challenge, error) {
	return f(req)
}

// NoopChecker returns a SwitchChecker that emits no challenges in either pass.
func NoopChecker() SwitchChecker {
	return CheckFunc(func(CheckRequest) ([]spec.Challenge, error) {
		return nil, nil
	})
}

// PassthroughChecker returns a SwitchChecker that preserves SelfChallenges in
// Pass 2 when replaying pre-seeded findings.
func PassthroughChecker() SwitchChecker {
	return CheckFunc(func(req CheckRequest) ([]spec.Challenge, error) {
		if req.Pass == Pass2 {
			return cloneChallenges(req.SelfChallenges), nil
		}
		return nil, nil
	})
}

// SwitchRegistry stores deterministic handlers keyed by spec.SwitchRole.
type SwitchRegistry struct {
	handlers map[spec.SwitchRole]SwitchChecker
}

// NewRegistry creates an empty SwitchRegistry.
func NewRegistry() *SwitchRegistry {
	return &SwitchRegistry{
		handlers: make(map[spec.SwitchRole]SwitchChecker, len(controlRoles)),
	}
}

// Register binds handler to role, rejecting invalid roles, nil handlers, or
// duplicate registrations.
func (r *SwitchRegistry) Register(role spec.SwitchRole, handler SwitchChecker) error {
	if r == nil {
		return fmt.Errorf("%w: nil SwitchRegistry", ErrInvalidConfig)
	}
	if !role.Valid() {
		return fmt.Errorf("%w: invalid switch role %q", ErrInvalidConfig, role)
	}
	if handler == nil {
		return fmt.Errorf("%w: nil handler for role %q", ErrInvalidConfig, role)
	}
	if _, exists := r.handlers[role]; exists {
		return fmt.Errorf("%w: duplicate handler for role %q", ErrInvalidConfig, role)
	}
	r.handlers[role] = handler
	return nil
}

// RegisterFunc binds fn to role using CheckFunc.
func (r *SwitchRegistry) RegisterFunc(role spec.SwitchRole, fn CheckFunc) error {
	if fn == nil {
		return fmt.Errorf("%w: nil CheckFunc for role %q", ErrInvalidConfig, role)
	}
	return r.Register(role, fn)
}

// Get returns the handler registered for role, if any.
func (r *SwitchRegistry) Get(role spec.SwitchRole) (SwitchChecker, bool) {
	if r == nil {
		return nil, false
	}
	h, ok := r.handlers[role]
	return h, ok
}

// Has reports whether role has a registered handler.
func (r *SwitchRegistry) Has(role spec.SwitchRole) bool {
	_, ok := r.Get(role)
	return ok
}

// Roles returns all registered roles in canonical order (D, N, L, C).
func (r *SwitchRegistry) Roles() []spec.SwitchRole {
	if r == nil {
		return nil
	}
	var out []spec.SwitchRole
	for _, role := range controlRoles {
		if _, ok := r.handlers[role]; ok {
			out = append(out, role)
		}
	}
	return out
}

// Clone returns an independent shallow copy of the registry's handler map.
func (r *SwitchRegistry) Clone() *SwitchRegistry {
	cp := NewRegistry()
	if r == nil {
		return cp
	}
	for _, role := range controlRoles {
		if h, ok := r.handlers[role]; ok {
			cp.handlers[role] = h
		}
	}
	return cp
}

// TurnInput describes one turn routed across the 6-slot neighborhood and resolved
// by the blinded deterministic resolver.
type TurnInput struct {
	EpisodeID        string
	Turn             int
	ReferenceTime    int64
	ControlMask      spec.ControlMask
	ReviewMode       spec.ReviewMode
	ChallengeEdges   []spec.ChallengeEdge
	OfflineSlots     []spec.SlotID
	OfflineSchedule  OfflineSchedule
	ObservationSlots map[string]spec.SlotID
	Observations     []spec.Observation
	Primary          *spec.Estimate
	Alternate        *spec.Estimate
	PriorPrimary     []spec.Estimate
	PriorAlternate   []spec.Estimate
	SeededChallenges []spec.Challenge
	Budgets          spec.BudgetLimits
}

// TurnResult records the full 2-pass routing trace, 6-slot roster, suppressed
// items, blinded resolution, and equivalence digest for one turn.
type TurnResult struct {
	EpisodeID            string                       `json:"episode_id"`
	Turn                 int                          `json:"turn"`
	ControlMask          spec.ControlMask             `json:"control_mask"`
	ReviewMode           spec.ReviewMode              `json:"review_mode"`
	ActiveEdges          []spec.ChallengeEdge         `json:"active_edges"`
	Roster               []SlotRosterEntry            `json:"roster"`
	Pass1RequestDigests  map[spec.SwitchRole]string   `json:"pass1_request_digests"`
	Pass2RequestDigests  map[spec.SwitchRole]string   `json:"pass2_request_digests"`
	Pass1Challenges      []spec.Challenge             `json:"pass1_challenges"`
	DeliveredByRecipient map[spec.SwitchRole][]string `json:"delivered_by_recipient"`
	Pass2Challenges      []spec.Challenge             `json:"pass2_challenges"`
	SuppressedChallenges []spec.Challenge             `json:"suppressed_challenges"`
	SuppressedSlots      []spec.SlotID                `json:"suppressed_slots"`
	Resolution           BlindedResolution            `json:"resolution"`
	ExecutionDigest      string                       `json:"execution_digest"`
}

// EpisodeInput describes a multi-turn episode routed sequentially with a
// turn-aware OfflineSchedule and bounded sliding-window memory.
type EpisodeInput struct {
	EpisodeID        string
	ControlMask      spec.ControlMask
	ReviewMode       spec.ReviewMode
	ChallengeEdges   []spec.ChallengeEdge
	OfflineSchedule  OfflineSchedule
	ObservationSlots map[string]spec.SlotID
	Observations     []spec.Observation
	Estimates        []spec.Estimate
	SeededChallenges []spec.Challenge
	Budgets          spec.BudgetLimits
}

// EpisodeResult collects per-turn routing outputs and the Depth-8 Fari session
// across an entire episode.
type EpisodeResult struct {
	EpisodeID string       `json:"episode_id"`
	Turns     []TurnResult `json:"turns"`
	Memory    fari.Session `json:"-"`
}

// Router executes 2-pass control routing over the 6 neighborhood slots
// (P, A, D, N, L, C), enforcing offline slot suppression, ChallengeEdge
// filtering, ReviewPrivate vs ReviewOverlapping isolation, and blinded resolution.
type Router struct {
	handlers map[spec.SwitchRole]SwitchChecker
	resolver *BlindedResolver
}

// NewRouter constructs a Router backed by an immutable snapshot of registry.
func NewRouter(registry *SwitchRegistry) (*Router, error) {
	if registry == nil {
		return nil, fmt.Errorf("%w: nil SwitchRegistry", ErrInvalidConfig)
	}
	return &Router{
		handlers: registry.Clone().handlers,
		resolver: NewBlindedResolver(),
	}, nil
}

// RouteTurn executes Pass 1, Pass 2, and blinded resolution for one turn.
func (r *Router) RouteTurn(in TurnInput) (TurnResult, error) {
	if r == nil {
		return TurnResult{}, fmt.Errorf("%w: nil Router", ErrInvalidConfig)
	}
	budgets := in.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	if err := budgets.Within(spec.DefaultBudgets()); err != nil {
		return TurnResult{}, err
	}
	if !spec.IsValidID(in.EpisodeID) {
		return TurnResult{}, fmt.Errorf("%w: invalid episode_id %q", spec.ErrInvalidID, in.EpisodeID)
	}
	if in.Turn < 1 || in.Turn > budgets.MaxObservations {
		return TurnResult{}, fmt.Errorf("%w: turn %d outside [1..%d]", spec.ErrBudgetExceeded, in.Turn, budgets.MaxObservations)
	}
	if in.ReferenceTime < 0 {
		return TurnResult{}, fmt.Errorf("%w: negative reference_time %d", spec.ErrInvalidContract, in.ReferenceTime)
	}
	if !in.ReviewMode.Valid() {
		return TurnResult{}, fmt.Errorf("%w: invalid review_mode %q", ErrInvalidConfig, in.ReviewMode)
	}
	if err := validateRoutingPlan(in.ControlMask, in.ReviewMode, in.ChallengeEdges); err != nil {
		return TurnResult{}, err
	}

	if err := in.OfflineSchedule.Validate(); err != nil {
		return TurnResult{}, err
	}
	offlineSet := make(map[spec.SlotID]struct{}, len(in.OfflineSlots))
	for _, s := range in.OfflineSlots {
		if !s.IsNeighborhoodSlot() {
			return TurnResult{}, fmt.Errorf("%w: offline slot %q is not a neighborhood slot", ErrInvalidConfig, s)
		}
		if _, dup := offlineSet[s]; dup {
			return TurnResult{}, fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidConfig, s)
		}
		offlineSet[s] = struct{}{}
	}
	for _, s := range in.OfflineSchedule.OfflineSlotsAt(in.Turn) {
		offlineSet[s] = struct{}{}
	}

	// Validate observations and apply offline slot attribution suppression.
	maxObsCount := budgets.MaxObservations * budgets.MaxSlots
	if len(in.Observations) > maxObsCount {
		return TurnResult{}, fmt.Errorf("%w: observation count %d exceeds %d", spec.ErrBudgetExceeded, len(in.Observations), maxObsCount)
	}
	allObsByID := make(map[string]spec.Observation, len(in.Observations))
	visibleObs := make([]spec.Observation, 0, len(in.Observations))
	suppressedObsIDs := make(map[string]struct{})
	suppressedObsSlots := make(map[spec.SlotID]bool)
	for _, obs := range in.Observations {
		if err := obs.Validate(); err != nil {
			return TurnResult{}, err
		}
		if obs.EpisodeID != in.EpisodeID {
			return TurnResult{}, fmt.Errorf("%w: observation %q episode mismatch", spec.ErrInvalidContract, obs.ID)
		}
		if _, dup := allObsByID[obs.ID]; dup {
			return TurnResult{}, fmt.Errorf("%w: duplicate observation %q", spec.ErrInvalidContract, obs.ID)
		}
		allObsByID[obs.ID] = obs

		if slot, mapped := in.ObservationSlots[obs.ID]; mapped {
			if !slot.IsNeighborhoodSlot() {
				return TurnResult{}, fmt.Errorf("%w: observation slot %q invalid", ErrInvalidConfig, slot)
			}
			_, slotOfflineNow := offlineSet[slot]
			if (slotOfflineNow && obs.Turn >= in.Turn) || in.OfflineSchedule.IsOffline(slot, obs.Turn) {
				suppressedObsIDs[obs.ID] = struct{}{}
				suppressedObsSlots[slot] = true
				continue
			}
		}
		visibleObs = append(visibleObs, cloneObservation(obs))
	}
	visibleObsByID := make(map[string]spec.Observation, len(visibleObs))
	for _, obs := range visibleObs {
		visibleObsByID[obs.ID] = obs
	}

	// Build 6-slot roster (P, A, D, N, L, C) and enforce observer suppression.
	rosterMap := make(map[spec.SlotID]*SlotRosterEntry, len(neighborhoodSlots))
	suppressedSlotsMap := make(map[spec.SlotID]struct{})
	for _, slot := range neighborhoodSlots {
		_, off := offlineSet[slot]
		enabled := true
		if !isObserverSlot(slot) {
			enabled = in.ControlMask.Has(spec.SwitchRole(slot))
		}
		status := spec.ReceiptOK
		suppressed := suppressedObsSlots[slot]
		if off {
			status = spec.ReceiptOffline
			suppressedSlotsMap[slot] = struct{}{}
			if enabled && !isObserverSlot(slot) {
				suppressed = true
			}
		} else if !enabled {
			status = spec.ReceiptSuppressed
		}
		rosterMap[slot] = &SlotRosterEntry{
			Slot:       slot,
			Enabled:    enabled,
			Online:     !off,
			Suppressed: suppressed,
			Status:     status,
		}
	}

	if in.Primary != nil {
		if err := validateBlindedEstimate(*in.Primary, in.EpisodeID, in.Turn, spec.RolePrimary); err != nil {
			return TurnResult{}, err
		}
	}
	if in.Alternate != nil {
		if err := validateBlindedEstimate(*in.Alternate, in.EpisodeID, in.Turn, spec.RoleAlternate); err != nil {
			return TurnResult{}, err
		}
	}

	var visiblePrim, visibleAlt *spec.Estimate
	if _, off := offlineSet[spec.SlotPrimary]; off {
		if in.Primary != nil {
			rosterMap[spec.SlotPrimary].Suppressed = true
		}
	} else if in.Primary != nil {
		visiblePrim = cloneEstimatePtr(in.Primary)
		rosterMap[spec.SlotPrimary].Cost.Calls = 1
		rosterMap[spec.SlotPrimary].Cost.EvidenceReads = len(in.Primary.SourceRefs)
	} else {
		rosterMap[spec.SlotPrimary].Status = spec.ReceiptAbstained
	}

	if _, off := offlineSet[spec.SlotAlternate]; off {
		if in.Alternate != nil {
			rosterMap[spec.SlotAlternate].Suppressed = true
		}
	} else if in.Alternate != nil {
		visibleAlt = cloneEstimatePtr(in.Alternate)
		rosterMap[spec.SlotAlternate].Cost.Calls = 1
		rosterMap[spec.SlotAlternate].Cost.EvidenceReads = len(in.Alternate.SourceRefs)
	} else {
		rosterMap[spec.SlotAlternate].Status = spec.ReceiptAbstained
	}

	priorPrim := cloneEstimates(in.PriorPrimary)
	priorAlt := cloneEstimates(in.PriorAlternate)

	// Partition seeded challenges: suppress disabled/offline sources, retain active online ones.
	seededByRole := make(map[spec.SwitchRole][]spec.Challenge, len(controlRoles))
	var suppressedChallenges []spec.Challenge
	for _, ch := range in.SeededChallenges {
		if err := ch.Validate(); err != nil {
			return TurnResult{}, err
		}
		if ch.EpisodeID != in.EpisodeID {
			return TurnResult{}, fmt.Errorf("%w: seeded challenge %q episode mismatch", spec.ErrInvalidContract, ch.ChallengeID)
		}
		slot := RoleSlot(ch.SourceCheck)
		_, off := offlineSet[slot]
		if !in.ControlMask.Has(ch.SourceCheck) || off || referencesSuppressedObs(ch, suppressedObsIDs) {
			rosterMap[slot].Suppressed = true
			suppressedChallenges = append(suppressedChallenges, cloneChallenge(ch))
			continue
		}
		if err := validateChallengeRefsKnown(ch, visibleObsByID); err != nil {
			return TurnResult{}, err
		}
		seededByRole[ch.SourceCheck] = append(seededByRole[ch.SourceCheck], cloneChallenge(ch))
	}

	// Pass 1: run every enabled, online switch in canonical order (D, N, L, C).
	pass1ReqDigests := make(map[spec.SwitchRole]string, len(controlRoles))
	pass1ByRole := make(map[spec.SwitchRole][]spec.Challenge, len(controlRoles))
	var pass1All []spec.Challenge

	for _, role := range controlRoles {
		slot := RoleSlot(role)
		entry := rosterMap[slot]
		if !entry.Enabled || !entry.Online {
			continue
		}
		handler, ok := r.handlers[role]
		if !ok {
			return TurnResult{}, fmt.Errorf("%w: role %q enabled and online", ErrMissingHandler, role)
		}
		req := CheckRequest{
			EpisodeID:      in.EpisodeID,
			Turn:           in.Turn,
			Pass:           Pass1,
			Role:           role,
			Observations:   cloneObservations(visibleObs),
			Primary:        cloneEstimatePtr(visiblePrim),
			Alternate:      cloneEstimatePtr(visibleAlt),
			PriorPrimary:   cloneEstimates(priorPrim),
			PriorAlternate: cloneEstimates(priorAlt),
			Budgets:        budgets,
		}
		reqDigest, err := spec.CanonicalDigest(req)
		if err != nil {
			return TurnResult{}, err
		}
		pass1ReqDigests[role] = reqDigest

		emitted, err := handler.Check(req)
		if err != nil {
			return TurnResult{}, fmt.Errorf("pass1 %s: %w", role, err)
		}
		entry.Cost.Calls++

		combined := append(cloneChallenges(seededByRole[role]), emitted...)
		if len(combined) > budgets.MaxChallengesPerCheck {
			return TurnResult{}, fmt.Errorf("%w: pass1 role %s emitted %d challenges (> %d)",
				spec.ErrBudgetExceeded, role, len(combined), budgets.MaxChallengesPerCheck)
		}
		validated := make([]spec.Challenge, 0, len(combined))
		for _, ch := range combined {
			if err := validateEmittedChallenge(ch, role, in.EpisodeID, visibleObsByID); err != nil {
				return TurnResult{}, err
			}
			validated = append(validated, cloneChallenge(ch))
		}
		slices.SortFunc(validated, compareChallengeDeterministic)
		pass1ByRole[role] = validated
		entry.Pass1Challenges = len(validated)
		entry.Cost.EvidenceReads += countChallengeUniqueRefs(validated)
		pass1All = append(pass1All, cloneChallenges(validated)...)
	}

	// Filter ChallengeEdges for Pass 2 (Private -> nil; Overlapping -> active & online endpoints only).
	effectiveOffline := make([]spec.SlotID, 0, len(offlineSet))
	for _, slot := range neighborhoodSlots {
		if _, off := offlineSet[slot]; off {
			effectiveOffline = append(effectiveOffline, slot)
		}
	}
	activeEdges := FilterChallengeEdges(in.ReviewMode, in.ControlMask, effectiveOffline, in.ChallengeEdges)
	inboundEdgeAllowed := make(map[spec.ChallengeEdge]bool, len(activeEdges))
	for _, e := range activeEdges {
		inboundEdgeAllowed[e] = true
	}

	// Pass 2: each enabled, online switch receives self Pass 1 + eligible peer challenges.
	pass2ReqDigests := make(map[spec.SwitchRole]string, len(controlRoles))
	deliveredByRecipient := make(map[spec.SwitchRole][]string, len(controlRoles))
	var pass2All []spec.Challenge

	for _, role := range controlRoles {
		slot := RoleSlot(role)
		entry := rosterMap[slot]
		if !entry.Enabled || !entry.Online {
			continue
		}
		handler := r.handlers[role]

		var peerChals []spec.Challenge
		var peerIDs []string
		peerBytes := 0
		if in.ReviewMode == spec.ReviewOverlapping {
			for _, srcRole := range controlRoles {
				if srcRole == role {
					continue
				}
				if !inboundEdgeAllowed[spec.ChallengeEdge{From: srcRole, To: role}] {
					continue
				}
				for _, ch := range pass1ByRole[srcRole] {
					if ch.RemainingRounds <= 0 {
						continue
					}
					delivered := cloneChallenge(ch)
					delivered.RemainingRounds--
					raw, err := delivered.CanonicalJSON()
					if err != nil {
						return TurnResult{}, err
					}
					peerBytes += len(raw)
					peerChals = append(peerChals, delivered)
					peerIDs = append(peerIDs, delivered.ChallengeID)
				}
			}
			if peerBytes > budgets.MaxPeerBytes {
				return TurnResult{}, fmt.Errorf("%w: inbound peer bytes %d to %s exceeds %d",
					spec.ErrBudgetExceeded, peerBytes, role, budgets.MaxPeerBytes)
			}
		}

		req := CheckRequest{
			EpisodeID:      in.EpisodeID,
			Turn:           in.Turn,
			Pass:           Pass2,
			Role:           role,
			Observations:   cloneObservations(visibleObs),
			Primary:        cloneEstimatePtr(visiblePrim),
			Alternate:      cloneEstimatePtr(visibleAlt),
			PriorPrimary:   cloneEstimates(priorPrim),
			PriorAlternate: cloneEstimates(priorAlt),
			SelfChallenges: cloneChallenges(pass1ByRole[role]),
			PeerChallenges: peerChals,
			Budgets:        budgets,
		}
		reqDigest, err := spec.CanonicalDigest(req)
		if err != nil {
			return TurnResult{}, err
		}
		pass2ReqDigests[role] = reqDigest
		if len(peerIDs) > 0 {
			deliveredByRecipient[role] = peerIDs
		}

		entry.InboundPeerChallenges = len(peerChals)
		entry.InboundPeerBytes = peerBytes
		entry.Cost.PeerBytes += peerBytes

		finalChals, err := handler.Check(req)
		if err != nil {
			return TurnResult{}, fmt.Errorf("pass2 %s: %w", role, err)
		}
		entry.Cost.Calls++

		if len(finalChals) > budgets.MaxChallengesPerCheck {
			return TurnResult{}, fmt.Errorf("%w: pass2 role %s emitted %d challenges (> %d)",
				spec.ErrBudgetExceeded, role, len(finalChals), budgets.MaxChallengesPerCheck)
		}
		outBytes := 0
		validatedFinal := make([]spec.Challenge, 0, len(finalChals))
		for _, ch := range finalChals {
			if err := validateEmittedChallenge(ch, role, in.EpisodeID, visibleObsByID); err != nil {
				return TurnResult{}, err
			}
			cl := cloneChallenge(ch)
			cl.RemainingRounds = 0 // Enforce single-generation termination.
			raw, err := cl.CanonicalJSON()
			if err != nil {
				return TurnResult{}, err
			}
			outBytes += len(raw)
			validatedFinal = append(validatedFinal, cl)
		}
		slices.SortFunc(validatedFinal, compareChallengeDeterministic)
		entry.Pass2Challenges = len(validatedFinal)
		entry.OutboundBytes = outBytes
		entry.Cost.PeerBytes += outBytes
		entry.Cost.EvidenceReads += countChallengeUniqueRefs(validatedFinal)
		if err := entry.Cost.Validate(); err != nil {
			return TurnResult{}, err
		}
		pass2All = append(pass2All, validatedFinal...)
	}

	slices.SortFunc(pass1All, compareChallengeDeterministic)
	slices.SortFunc(pass2All, compareChallengeDeterministic)
	slices.SortFunc(suppressedChallenges, compareChallengeDeterministic)

	// Blinded deterministic resolution: zero worker, model, or treatment labels.
	resolution, err := r.resolver.ResolveBounded(BlindedResolveInput{
		EpisodeID:      in.EpisodeID,
		Turn:           in.Turn,
		ReferenceTime:  in.ReferenceTime,
		Observations:   cloneObservations(visibleObs),
		Primary:        cloneEstimatePtr(visiblePrim),
		Alternate:      cloneEstimatePtr(visibleAlt),
		Proposals:      cloneChallenges(pass2All),
		PriorPrimary:   cloneEstimates(in.PriorPrimary),
		PriorAlternate: cloneEstimates(in.PriorAlternate),
		Budgets:        budgets,
	})
	if err != nil {
		return TurnResult{}, err
	}

	roster := make([]SlotRosterEntry, 0, len(neighborhoodSlots))
	for _, slot := range neighborhoodSlots {
		roster = append(roster, *rosterMap[slot])
	}
	var suppressedSlots []spec.SlotID
	for _, slot := range neighborhoodSlots {
		if _, ok := suppressedSlotsMap[slot]; ok {
			suppressedSlots = append(suppressedSlots, slot)
		}
	}

	execDigest, err := computeExecutionDigest(
		roster,
		pass1ReqDigests,
		pass2ReqDigests,
		pass1All,
		deliveredByRecipient,
		pass2All,
		suppressedChallenges,
		resolution,
	)
	if err != nil {
		return TurnResult{}, err
	}

	return TurnResult{
		EpisodeID:            in.EpisodeID,
		Turn:                 in.Turn,
		ControlMask:          in.ControlMask,
		ReviewMode:           in.ReviewMode,
		ActiveEdges:          nonNilChallengeEdges(activeEdges),
		Roster:               roster,
		Pass1RequestDigests:  pass1ReqDigests,
		Pass2RequestDigests:  pass2ReqDigests,
		Pass1Challenges:      nonNilChallenges(pass1All),
		DeliveredByRecipient: deliveredByRecipient,
		Pass2Challenges:      nonNilChallenges(pass2All),
		SuppressedChallenges: nonNilChallenges(suppressedChallenges),
		SuppressedSlots:      nonNilSlots(suppressedSlots),
		Resolution:           resolution,
		ExecutionDigest:      execDigest,
	}, nil
}

// RouteEpisode runs all turns 1..maxTurn sequentially while enforcing the
// OfflineSchedule (preserving earlier records before FromTurn) and recording each
// resolved turn into a bounded Depth-8 fari.Session.
func (r *Router) RouteEpisode(in EpisodeInput) (EpisodeResult, error) {
	if r == nil {
		return EpisodeResult{}, fmt.Errorf("%w: nil Router", ErrInvalidConfig)
	}
	if !spec.IsValidID(in.EpisodeID) {
		return EpisodeResult{}, fmt.Errorf("%w: invalid episode_id %q", spec.ErrInvalidID, in.EpisodeID)
	}
	if err := in.OfflineSchedule.Validate(); err != nil {
		return EpisodeResult{}, err
	}
	budgets := in.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	if err := budgets.Within(spec.DefaultBudgets()); err != nil {
		return EpisodeResult{}, err
	}

	maxTurn := 0
	for _, obs := range in.Observations {
		if obs.Turn > maxTurn {
			maxTurn = obs.Turn
		}
	}
	primByTurn := make(map[int]*spec.Estimate)
	altByTurn := make(map[int]*spec.Estimate)
	for _, est := range in.Estimates {
		if err := est.Validate(); err != nil {
			return EpisodeResult{}, err
		}
		if est.EpisodeID != in.EpisodeID {
			return EpisodeResult{}, fmt.Errorf("%w: estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
		}
		if est.Turn > maxTurn {
			maxTurn = est.Turn
		}
		cp := cloneEstimate(est)
		switch est.Role {
		case spec.RolePrimary:
			primByTurn[est.Turn] = &cp
		case spec.RoleAlternate:
			altByTurn[est.Turn] = &cp
		}
	}
	if maxTurn == 0 || maxTurn > budgets.MaxObservations {
		return EpisodeResult{}, fmt.Errorf("%w: max turn %d outside [1..%d]", spec.ErrBudgetExceeded, maxTurn, budgets.MaxObservations)
	}

	// Filter observations respecting per-turn offline schedule across the episode.
	estByRev := make(map[string]spec.Estimate, len(in.Estimates))
	for _, e := range in.Estimates {
		estByRev[e.RevisionID] = e
	}
	chalsByTurn := make(map[int][]spec.Challenge)
	for _, ch := range in.SeededChallenges {
		turn := 0
		if est, ok := estByRev[ch.TargetRevisionID]; ok {
			turn = est.Turn
		}
		if turn == 0 {
			turn = 1
		}
		chalsByTurn[turn] = append(chalsByTurn[turn], cloneChallenge(ch))
	}

	out := EpisodeResult{
		EpisodeID: in.EpisodeID,
		Turns:     make([]TurnResult, 0, maxTurn),
	}

	var priorPrim []spec.Estimate
	var priorAlt []spec.Estimate
	for turn := 1; turn <= maxTurn; turn++ {
		offlineAtTurn := in.OfflineSchedule.OfflineSlotsAt(turn)
		var turnObs []spec.Observation
		for _, obs := range in.Observations {
			if obs.Turn > turn+1 {
				continue
			}
			turnObs = append(turnObs, cloneObservation(obs))
		}
		// Include turn+1 primary and alternate in PriorPrimary/PriorAlternate if already
		// observed and online at turn+1 so causal-window checks (e.g. ABA flicker on replay)
		// see the same preserved records regardless of which observer survived.
		priorWithWindow := cloneEstimates(priorPrim)
		if nextP, ok := primByTurn[turn+1]; ok && !in.OfflineSchedule.IsOffline(spec.SlotPrimary, turn+1) {
			priorWithWindow = append(priorWithWindow, cloneEstimate(*nextP))
		}
		priorAltWithWindow := cloneEstimates(priorAlt)
		if nextA, ok := altByTurn[turn+1]; ok && !in.OfflineSchedule.IsOffline(spec.SlotAlternate, turn+1) {
			priorAltWithWindow = append(priorAltWithWindow, cloneEstimate(*nextA))
		}

		res, err := r.RouteTurn(TurnInput{
			EpisodeID:        in.EpisodeID,
			Turn:             turn,
			ControlMask:      in.ControlMask,
			ReviewMode:       in.ReviewMode,
			ChallengeEdges:   in.ChallengeEdges,
			OfflineSlots:     offlineAtTurn,
			OfflineSchedule:  in.OfflineSchedule,
			ObservationSlots: in.ObservationSlots,
			Observations:     turnObs,
			Primary:          primByTurn[turn],
			Alternate:        altByTurn[turn],
			PriorPrimary:     priorWithWindow,
			PriorAlternate:   priorAltWithWindow,
			SeededChallenges: chalsByTurn[turn],
			Budgets:          budgets,
		})
		if err != nil {
			return EpisodeResult{}, err
		}
		out.Turns = append(out.Turns, res)
		out.Memory.RememberSpec(res.Resolution.Resolved)

		if p := primByTurn[turn]; p != nil && !in.OfflineSchedule.IsOffline(spec.SlotPrimary, turn) {
			priorPrim = append(priorPrim, cloneEstimate(*p))
		}
		if a := altByTurn[turn]; a != nil && !in.OfflineSchedule.IsOffline(spec.SlotAlternate, turn) {
			priorAlt = append(priorAlt, cloneEstimate(*a))
		}
	}
	return out, nil
}

// EquivalencePairProof summarizes the equivalence verification for one of the
// five empty/singleton control masks (none, D, N, L, C) across ReviewPrivate
// and ReviewOverlapping.
type EquivalencePairProof struct {
	MaskCode           string           `json:"mask_code"`
	Mask               spec.ControlMask `json:"mask"`
	PrivateDigest      string           `json:"private_digest"`
	OverlappingDigest  string           `json:"overlapping_digest"`
	ViewDigest         string           `json:"view_digest"`
	Pass2Count         int              `json:"pass2_count"`
	IdenticalPass2     bool             `json:"identical_pass2"`
	IdenticalResolved  bool             `json:"identical_resolved"`
	IdenticalExecution bool             `json:"identical_execution"`
}

// EquivalenceProof records the verification of all 5 empty/singleton masks and
// the reduction from 32 logical conditions (16 masks x 2 modes) to 27 distinct
// executions.
type EquivalenceProof struct {
	Pairs             []EquivalencePairProof `json:"pairs"`
	LogicalConditions int                    `json:"logical_conditions"`
	DistinctCounts    int                    `json:"distinct_counts"`
}

var emptyAndSingletonMasks = []spec.ControlMask{
	{},
	{Depth: true},
	{Noise: true},
	{Lateral: true},
	{ThreeSixty: true},
}

// ProveEmptySingletonEquivalence runs the router on baseInput across all five
// empty/singleton masks (none, D, N, L, C) in both ReviewPrivate and
// ReviewOverlapping modes, proving identical Pass-1/Pass-2 requests, identical
// Pass-2 challenges, identical resource accounting, and identical blinded
// resolutions (collapsing 32 logical conditions to 27 distinct executions).
func ProveEmptySingletonEquivalence(r *Router, baseInput TurnInput) (EquivalenceProof, error) {
	if r == nil {
		return EquivalenceProof{}, fmt.Errorf("%w: nil Router", ErrInvalidConfig)
	}
	proof := EquivalenceProof{
		Pairs:             make([]EquivalencePairProof, 0, len(emptyAndSingletonMasks)),
		LogicalConditions: TotalLogicalConditions,
		DistinctCounts:    TotalDistinctExecutions,
	}
	_, distinct := EnumerateLogicalConditions()
	if distinct != TotalDistinctExecutions {
		return EquivalenceProof{}, fmt.Errorf("%w: logical condition distinct count %d != %d",
			ErrEquivalenceFailed, distinct, TotalDistinctExecutions)
	}

	for _, mask := range emptyAndSingletonMasks {
		privIn := baseInput
		privIn.ControlMask = mask
		privIn.ReviewMode = spec.ReviewPrivate
		privIn.ChallengeEdges = nil

		ovIn := baseInput
		ovIn.ControlMask = mask
		ovIn.ReviewMode = spec.ReviewOverlapping
		ovIn.ChallengeEdges = nil // Empty/singleton masks have 0 eligible inter-control edges.

		privRes, err := r.RouteTurn(privIn)
		if err != nil {
			return EquivalenceProof{}, fmt.Errorf("private mask %s: %w", mask.MaskCode(), err)
		}
		ovRes, err := r.RouteTurn(ovIn)
		if err != nil {
			return EquivalenceProof{}, fmt.Errorf("overlapping mask %s: %w", mask.MaskCode(), err)
		}

		privP2Digest, err := spec.CanonicalDigest(privRes.Pass2Challenges)
		if err != nil {
			return EquivalenceProof{}, err
		}
		ovP2Digest, err := spec.CanonicalDigest(ovRes.Pass2Challenges)
		if err != nil {
			return EquivalenceProof{}, err
		}

		samePass2 := privP2Digest == ovP2Digest
		sameResolved := privRes.Resolution.ViewDigest == ovRes.Resolution.ViewDigest
		sameExec := privRes.ExecutionDigest == ovRes.ExecutionDigest

		if !samePass2 || !sameResolved || !sameExec {
			return EquivalenceProof{}, fmt.Errorf("%w: mask %s diverged (pass2=%v resolved=%v exec=%v)",
				ErrEquivalenceFailed, mask.MaskCode(), samePass2, sameResolved, sameExec)
		}

		proof.Pairs = append(proof.Pairs, EquivalencePairProof{
			MaskCode:           mask.MaskCode(),
			Mask:               mask,
			PrivateDigest:      privRes.ExecutionDigest,
			OverlappingDigest:  ovRes.ExecutionDigest,
			ViewDigest:         privRes.Resolution.ViewDigest,
			Pass2Count:         len(privRes.Pass2Challenges),
			IdenticalPass2:     samePass2,
			IdenticalResolved:  sameResolved,
			IdenticalExecution: sameExec,
		})
	}
	return proof, nil
}

func validateRoutingPlan(mask spec.ControlMask, mode spec.ReviewMode, edges []spec.ChallengeEdge) error {
	if mode == spec.ReviewPrivate && len(edges) > 0 {
		return fmt.Errorf("%w: private review cannot enable challenge edges", spec.ErrInvalidContract)
	}
	if len(edges) > 12 {
		return fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
	}
	seen := make(map[spec.ChallengeEdge]struct{}, len(edges))
	for _, e := range edges {
		if err := e.Validate(); err != nil {
			return err
		}
		if !mask.Has(e.From) || !mask.Has(e.To) {
			return fmt.Errorf("%w: challenge edge %s->%s uses inactive control", spec.ErrInvalidContract, e.From, e.To)
		}
		if _, dup := seen[e]; dup {
			return fmt.Errorf("%w: duplicate challenge edge %s->%s", spec.ErrInvalidContract, e.From, e.To)
		}
		seen[e] = struct{}{}
	}
	return nil
}

func validateEmittedChallenge(ch spec.Challenge, expectedRole spec.SwitchRole, episodeID string, visibleObs map[string]spec.Observation) error {
	if err := ch.Validate(); err != nil {
		return err
	}
	if ch.EpisodeID != episodeID {
		return fmt.Errorf("%w: challenge %q episode %q != %q", ErrHandlerViolation, ch.ChallengeID, ch.EpisodeID, episodeID)
	}
	if ch.SourceCheck != expectedRole {
		return fmt.Errorf("%w: role %q emitted challenge claiming source_check %q", ErrHandlerViolation, expectedRole, ch.SourceCheck)
	}
	return validateChallengeRefsKnown(ch, visibleObs)
}

func validateChallengeRefsKnown(ch spec.Challenge, visibleObs map[string]spec.Observation) error {
	for _, ref := range ch.SupportingRefs {
		if _, ok := visibleObs[ref]; !ok {
			return fmt.Errorf("%w: challenge %q references unknown or suppressed supporting_ref %q", ErrHandlerViolation, ch.ChallengeID, ref)
		}
	}
	for _, ref := range ch.ConflictingRefs {
		if _, ok := visibleObs[ref]; !ok {
			return fmt.Errorf("%w: challenge %q references unknown or suppressed conflicting_ref %q", ErrHandlerViolation, ch.ChallengeID, ref)
		}
	}
	return nil
}

func referencesSuppressedObs(ch spec.Challenge, suppressedObs map[string]struct{}) bool {
	for _, ref := range ch.SupportingRefs {
		if _, ok := suppressedObs[ref]; ok {
			return true
		}
	}
	for _, ref := range ch.ConflictingRefs {
		if _, ok := suppressedObs[ref]; ok {
			return true
		}
	}
	return false
}

func countChallengeUniqueRefs(chals []spec.Challenge) int {
	seen := make(map[string]struct{})
	for _, ch := range chals {
		for _, r := range ch.SupportingRefs {
			seen[r] = struct{}{}
		}
		for _, r := range ch.ConflictingRefs {
			seen[r] = struct{}{}
		}
	}
	return len(seen)
}

func isObserverSlot(s spec.SlotID) bool {
	return s == spec.SlotPrimary || s == spec.SlotAlternate
}

func computeExecutionDigest(
	roster []SlotRosterEntry,
	pass1ReqDigests map[spec.SwitchRole]string,
	pass2ReqDigests map[spec.SwitchRole]string,
	pass1All []spec.Challenge,
	deliveredByRecipient map[spec.SwitchRole][]string,
	pass2All []spec.Challenge,
	suppressedChallenges []spec.Challenge,
	resolution BlindedResolution,
) (string, error) {
	type roleDigest struct {
		Role   spec.SwitchRole `json:"role"`
		Digest string          `json:"digest"`
	}
	type deliveryRecord struct {
		Role spec.SwitchRole `json:"role"`
		IDs  []string        `json:"ids"`
	}
	p1d := make([]roleDigest, 0, len(controlRoles))
	p2d := make([]roleDigest, 0, len(controlRoles))
	del := make([]deliveryRecord, 0, len(controlRoles))
	for _, r := range controlRoles {
		if d, ok := pass1ReqDigests[r]; ok {
			p1d = append(p1d, roleDigest{Role: r, Digest: d})
		}
		if d, ok := pass2ReqDigests[r]; ok {
			p2d = append(p2d, roleDigest{Role: r, Digest: d})
		}
		if ids, ok := deliveredByRecipient[r]; ok {
			del = append(del, deliveryRecord{Role: r, IDs: ids})
		}
	}
	payload := struct {
		Roster               []SlotRosterEntry `json:"roster"`
		Pass1RequestDigests  []roleDigest      `json:"pass1_request_digests"`
		Pass2RequestDigests  []roleDigest      `json:"pass2_request_digests"`
		Pass1Challenges      []spec.Challenge  `json:"pass1_challenges"`
		DeliveredByRecipient []deliveryRecord  `json:"delivered_by_recipient"`
		Pass2Challenges      []spec.Challenge  `json:"pass2_challenges"`
		SuppressedChallenges []spec.Challenge  `json:"suppressed_challenges"`
		Resolution           BlindedResolution `json:"resolution"`
	}{
		Roster:               roster,
		Pass1RequestDigests:  p1d,
		Pass2RequestDigests:  p2d,
		Pass1Challenges:      nonNilChallenges(pass1All),
		DeliveredByRecipient: del,
		Pass2Challenges:      nonNilChallenges(pass2All),
		SuppressedChallenges: nonNilChallenges(suppressedChallenges),
		Resolution:           resolution,
	}
	return spec.CanonicalDigest(payload)
}

func nonNilChallengeEdges(s []spec.ChallengeEdge) []spec.ChallengeEdge {
	if s == nil {
		return []spec.ChallengeEdge{}
	}
	return s
}

func nonNilChallenges(s []spec.Challenge) []spec.Challenge {
	if s == nil {
		return []spec.Challenge{}
	}
	return s
}

func nonNilSlots(s []spec.SlotID) []spec.SlotID {
	if s == nil {
		return []spec.SlotID{}
	}
	return s
}
