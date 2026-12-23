package model

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// AuditPolicy configures fail-closed deadline, capability, token, and USD budget
// bounds enforced by AuditedInvoker. Zero values mean unbounded for that limit.
type AuditPolicy struct {
	DefaultTimeout        time.Duration `json:"default_timeout,omitempty"`
	MaxTimeout            time.Duration `json:"max_timeout,omitempty"`
	MaxCalls              int           `json:"max_calls,omitempty"`
	MaxInputTokens        int           `json:"max_input_tokens,omitempty"`
	MaxOutputTokens       int           `json:"max_output_tokens,omitempty"`
	MaxTotalTokensPerCall int           `json:"max_total_tokens_per_call,omitempty"`
	TotalTokenBudget      int           `json:"total_token_budget,omitempty"`
	MaxCostUSD            float64       `json:"max_cost_usd,omitempty"`
	EnforceCapabilities   bool          `json:"enforce_capabilities,omitempty"`
	RequireJSON           bool          `json:"require_json,omitempty"`
}

// Validate checks that all configured policy bounds are non-negative and finite.
func (p AuditPolicy) Validate() error {
	if p.DefaultTimeout < 0 || p.MaxTimeout < 0 {
		return fmt.Errorf("%w: timeout bounds must be non-negative", ErrInvalidRequirement)
	}
	if p.MaxCalls < 0 || p.MaxInputTokens < 0 || p.MaxOutputTokens < 0 ||
		p.MaxTotalTokensPerCall < 0 || p.TotalTokenBudget < 0 {
		return fmt.Errorf("%w: call/token budgets must be non-negative", ErrInvalidRequirement)
	}
	if p.MaxCostUSD < 0 || math.IsNaN(p.MaxCostUSD) || math.IsInf(p.MaxCostUSD, 0) {
		return fmt.Errorf("%w: max_cost_usd must be finite and non-negative", ErrInvalidRequirement)
	}
	return nil
}

// AuditRecord captures one invocation attempt (succeeded or failed) in the
// AuditedInvoker ledger.
type AuditRecord struct {
	Sequence      int           `json:"sequence"`
	ModelID       string        `json:"model_id"`
	InputDigest   string        `json:"input_digest,omitempty"`
	OutputDigest  string        `json:"output_digest,omitempty"`
	ReceiptDigest string        `json:"receipt_digest,omitempty"`
	Usage         TokenUsage    `json:"usage"`
	Latency       time.Duration `json:"latency"`
	StartedAt     time.Time     `json:"started_at"`
	CompletedAt   time.Time     `json:"completed_at"`
	Error         string        `json:"error,omitempty"`
}

// AuditStats summarizes cumulative resource usage and outcomes on an AuditedInvoker.
type AuditStats struct {
	Calls        int     `json:"calls"`
	Succeeded    int     `json:"succeeded"`
	Failed       int     `json:"failed"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
	EstimatedUSD float64 `json:"estimated_usd"`
}

// AuditOption configures optional settings on AuditedInvoker.
type AuditOption func(*AuditedInvoker)

// WithAuditClock overrides the clock used for timestamps and latency measurement.
func WithAuditClock(now func() time.Time) AuditOption {
	return func(a *AuditedInvoker) {
		if now != nil {
			a.now = now
		}
	}
}

// AuditedInvoker wraps any ModelInvoker to enforce deadlines, per-call and
// cumulative budgets, capability/JSON checks, and SHA-256 input/output attestation.
type AuditedInvoker struct {
	card   ModelCard
	inner  ModelInvoker
	policy AuditPolicy
	now    func() time.Time

	mu      sync.Mutex
	stats   AuditStats
	records []AuditRecord
}

// NewAuditedInvoker constructs a concurrency-safe Layer 3 enforcement wrapper.
func NewAuditedInvoker(card ModelCard, inner ModelInvoker, policy AuditPolicy, opts ...AuditOption) (*AuditedInvoker, error) {
	if err := card.Validate(); err != nil {
		return nil, err
	}
	if inner == nil {
		return nil, fmt.Errorf("%w: inner ModelInvoker is nil", ErrInvalidInvocation)
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	cp := card.Clone()
	cp.Identity.ID = strings.TrimSpace(cp.Identity.ID)
	cp.Identity.Name = strings.TrimSpace(cp.Identity.Name)
	if cp.Identity.ID == "" {
		cp.Identity.ID = cp.Identity.Name
	}
	if cp.Identity.Name == "" {
		cp.Identity.Name = cp.Identity.ID
	}
	a := &AuditedInvoker{
		card:   cp,
		inner:  inner,
		policy: policy,
		now:    time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a, nil
}

// Card returns a clone of the bound ModelCard.
func (a *AuditedInvoker) Card() ModelCard {
	return a.card.Clone()
}

// Stats returns a snapshot of cumulative calls, tokens, and USD cost.
func (a *AuditedInvoker) Stats() AuditStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Records returns a cloned slice of all invocation audit records in call order.
func (a *AuditedInvoker) Records() []AuditRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.records)
}

// Invoke validates inv, reserves call budget, enforces ctx deadlines, invokes
// the wrapped ModelInvoker, verifies budgets and SHA-256 attestations, and
// returns an AttestedReply.
func (a *AuditedInvoker) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	startedAt := a.now().UTC()
	if a.card.Disabled {
		err := fmt.Errorf("%w: %s", ErrModelDisabled, a.card.Identity.ID)
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}
	if err := ctx.Err(); err != nil {
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}

	prepared, wantInDigest, err := a.prepareInvocation(inv)
	if err != nil {
		a.appendRejectedRecord("", startedAt, err)
		return AttestedReply{}, err
	}

	seq, err := a.admitCall(wantInDigest, startedAt)
	if err != nil {
		return AttestedReply{}, err
	}

	callCtx, cancel := a.applyDeadline(ctx)
	defer cancel()

	type invokeResult struct {
		reply AttestedReply
		err   error
	}
	ch := make(chan invokeResult, 1)
	go func() {
		r, e := a.inner.Invoke(callCtx, prepared.Clone())
		ch <- invokeResult{reply: r, err: e}
	}()

	var res invokeResult
	select {
	case res = <-ch:
	case <-callCtx.Done():
		err := callCtx.Err()
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, err)
		return AttestedReply{}, err
	}
	if ctxErr := callCtx.Err(); ctxErr != nil {
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, ctxErr)
		return AttestedReply{}, ctxErr
	}
	if res.err != nil {
		a.finalizeFailure(seq, wantInDigest, TokenUsage{}, startedAt, res.err)
		return AttestedReply{}, res.err
	}

	reply, err := a.attestAndVerifyReply(prepared, wantInDigest, res.reply, startedAt)
	if err != nil {
		a.finalizeFailure(seq, wantInDigest, res.reply.Usage, startedAt, err)
		return AttestedReply{}, err
	}

	if err := a.commitUsageAndCheckBudgets(seq, reply, startedAt); err != nil {
		return AttestedReply{}, err
	}
	return reply.Clone(), nil
}

func (a *AuditedInvoker) prepareInvocation(inv Invocation) (Invocation, string, error) {
	if err := inv.Validate(); err != nil {
		return Invocation{}, "", err
	}
	prepared := inv.Clone()
	if strings.TrimSpace(prepared.Model) != "" && prepared.Model != a.card.Identity.ID && prepared.Model != a.card.Identity.Name {
		return Invocation{}, "", fmt.Errorf("%w: invocation targets %q, card is %q", ErrModelMismatch, prepared.Model, a.card.Identity.ID)
	}
	if a.card.MaxOutputTokens > 0 && prepared.MaxOutputTokens > a.card.MaxOutputTokens {
		return Invocation{}, "", fmt.Errorf("%w: requested max_output_tokens %d exceeds model limit %d",
			ErrBudgetExceeded, prepared.MaxOutputTokens, a.card.MaxOutputTokens)
	}
	if a.policy.MaxOutputTokens > 0 && prepared.MaxOutputTokens > a.policy.MaxOutputTokens {
		return Invocation{}, "", fmt.Errorf("%w: requested max_output_tokens %d exceeds policy limit %d",
			ErrBudgetExceeded, prepared.MaxOutputTokens, a.policy.MaxOutputTokens)
	}
	if a.policy.EnforceCapabilities {
		if err := a.checkCapabilities(prepared); err != nil {
			return Invocation{}, "", err
		}
	}
	for i := range prepared.Media {
		sum, err := prepared.Media[i].EffectiveSHA256()
		if err != nil {
			return Invocation{}, "", err
		}
		if sum != "" {
			prepared.Media[i].SHA256 = sum
		}
	}
	digest, err := ComputeInputDigest(prepared)
	if err != nil {
		return Invocation{}, "", err
	}
	return prepared, digest, nil
}

func (a *AuditedInvoker) checkCapabilities(inv Invocation) error {
	if (inv.RequireJSON || len(inv.JSONSchema) > 0 || a.policy.RequireJSON) && !a.card.HasCapability(CapabilityStructuredJSON) {
		return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityStructuredJSON)
	}
	if inv.Seed != nil && !a.card.HasCapability(CapabilityDeterministicSeed) {
		return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityDeterministicSeed)
	}
	for _, m := range inv.Media {
		kind := normalizeToken(m.Kind)
		mime := normalizeToken(m.MIMEType)
		switch {
		case kind == "image" || strings.HasPrefix(mime, "image/"):
			if !a.card.HasCapability(CapabilityVision) {
				return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityVision)
			}
		case kind == "audio" || strings.HasPrefix(mime, "audio/"):
			if !a.card.HasCapability(CapabilityAudio) {
				return fmt.Errorf("%w: model %s lacks capability %s", ErrInvalidInvocation, a.card.Identity.ID, CapabilityAudio)
			}
		}
	}
	return nil
}

func (a *AuditedInvoker) applyDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		timeout := a.policy.DefaultTimeout
		if a.policy.MaxTimeout > 0 && (timeout == 0 || a.policy.MaxTimeout < timeout) {
			timeout = a.policy.MaxTimeout
		}
		if timeout > 0 {
			return context.WithTimeout(ctx, timeout)
		}
		return ctx, func() {}
	}
	if a.policy.MaxTimeout > 0 {
		capDeadline := time.Now().Add(a.policy.MaxTimeout)
		if capDeadline.Before(deadline) {
			return context.WithDeadline(ctx, capDeadline)
		}
	}
	return ctx, func() {}
}

func (a *AuditedInvoker) admitCall(inputDigest string, startedAt time.Time) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.policy.MaxCalls > 0 && a.stats.Calls >= a.policy.MaxCalls {
		err := fmt.Errorf("%w: max calls %d reached", ErrBudgetExceeded, a.policy.MaxCalls)
		a.stats.Failed++
		a.records = append(a.records, AuditRecord{
			Sequence:    len(a.records) + 1,
			ModelID:     a.card.Identity.ID,
			InputDigest: inputDigest,
			StartedAt:   startedAt,
			CompletedAt: a.now().UTC(),
			Error:       err.Error(),
		})
		return 0, err
	}
	if a.policy.TotalTokenBudget > 0 && a.stats.TotalTokens >= a.policy.TotalTokenBudget {
		err := fmt.Errorf("%w: total token budget %d exhausted (%d used)",
			ErrBudgetExceeded, a.policy.TotalTokenBudget, a.stats.TotalTokens)
		a.stats.Failed++
		a.records = append(a.records, AuditRecord{
			Sequence:    len(a.records) + 1,
			ModelID:     a.card.Identity.ID,
			InputDigest: inputDigest,
			StartedAt:   startedAt,
			CompletedAt: a.now().UTC(),
			Error:       err.Error(),
		})
		return 0, err
	}
	if a.policy.MaxCostUSD > 0 && a.stats.EstimatedUSD >= a.policy.MaxCostUSD-1e-12 {
		err := fmt.Errorf("%w: max cost $%.6f exhausted ($%.6f used)",
			ErrBudgetExceeded, a.policy.MaxCostUSD, a.stats.EstimatedUSD)
		a.stats.Failed++
		a.records = append(a.records, AuditRecord{
			Sequence:    len(a.records) + 1,
			ModelID:     a.card.Identity.ID,
			InputDigest: inputDigest,
			StartedAt:   startedAt,
			CompletedAt: a.now().UTC(),
			Error:       err.Error(),
		})
		return 0, err
	}
	a.stats.Calls++
	seq := len(a.records) + 1
	a.records = append(a.records, AuditRecord{
		Sequence:    seq,
		ModelID:     a.card.Identity.ID,
		InputDigest: inputDigest,
		StartedAt:   startedAt,
	})
	return seq, nil
}

func (a *AuditedInvoker) appendRejectedRecord(inputDigest string, startedAt time.Time, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Failed++
	a.records = append(a.records, AuditRecord{
		Sequence:    len(a.records) + 1,
		ModelID:     a.card.Identity.ID,
		InputDigest: inputDigest,
		StartedAt:   startedAt,
		CompletedAt: a.now().UTC(),
		Error:       err.Error(),
	})
}

func (a *AuditedInvoker) finalizeFailure(seq int, inputDigest string, usage TokenUsage, startedAt time.Time, err error) {
	completedAt := a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Failed++
	if usage.Validate() == nil {
		if usage.TotalTokens == 0 {
			usage.TotalTokens = usage.InputTokens + usage.OutputTokens
		}
		if usage.EstimatedUSD == 0 && a.card.CostPer1KTokens > 0 {
			usage.EstimatedUSD = float64(usage.EffectiveTotal()) / 1000.0 * a.card.CostPer1KTokens
		}
		a.stats.InputTokens += usage.InputTokens
		a.stats.OutputTokens += usage.OutputTokens
		a.stats.TotalTokens += usage.EffectiveTotal()
		a.stats.EstimatedUSD += usage.EstimatedUSD
	}
	idx := seq - 1
	if idx >= 0 && idx < len(a.records) {
		a.records[idx].InputDigest = inputDigest
		a.records[idx].Usage = usage
		a.records[idx].Latency = maxDuration(completedAt.Sub(startedAt), 0)
		a.records[idx].CompletedAt = completedAt
		a.records[idx].Error = err.Error()
	}
}

func (a *AuditedInvoker) attestAndVerifyReply(prepared Invocation, wantInDigest string, raw AttestedReply, startedAt time.Time) (AttestedReply, error) {
	reply := raw.Clone()
	if err := reply.Usage.Validate(); err != nil {
		return AttestedReply{}, err
	}
	if reply.Usage.TotalTokens == 0 {
		reply.Usage.TotalTokens = reply.Usage.InputTokens + reply.Usage.OutputTokens
	}
	if reply.Usage.EstimatedUSD == 0 && a.card.CostPer1KTokens > 0 {
		reply.Usage.EstimatedUSD = float64(reply.Usage.EffectiveTotal()) / 1000.0 * a.card.CostPer1KTokens
	}

	if err := a.verifyIdentityAndDomain(&reply); err != nil {
		return AttestedReply{}, err
	}

	if prepared.RequireJSON || len(prepared.JSONSchema) > 0 || a.policy.RequireJSON {
		if len(reply.ParsedJSON) == 0 {
			trimmed := strings.TrimSpace(reply.Text)
			if trimmed == "" || !json.Valid([]byte(trimmed)) {
				return AttestedReply{}, fmt.Errorf("%w: reply does not contain valid JSON", ErrInvalidResponse)
			}
			reply.ParsedJSON = json.RawMessage(trimmed)
		} else if !json.Valid(reply.ParsedJSON) {
			return AttestedReply{}, fmt.Errorf("%w: reply parsed_json is invalid JSON", ErrInvalidResponse)
		}
	}

	// Verify any pre-existing digests before stamping the audited envelope.
	if reply.InputDigest != "" {
		gotIn, err := NormalizeSHA256(reply.InputDigest)
		if err != nil || gotIn != wantInDigest {
			return AttestedReply{}, fmt.Errorf("%w: inner reply input_digest %q != %s", ErrDigestMismatch, reply.InputDigest, wantInDigest)
		}
	}
	wantOutDigest := ComputeOutputDigest(reply)
	if reply.OutputDigest != "" {
		gotOut, err := NormalizeSHA256(reply.OutputDigest)
		if err != nil || gotOut != wantOutDigest {
			return AttestedReply{}, fmt.Errorf("%w: inner reply output_digest %q != %s", ErrDigestMismatch, reply.OutputDigest, wantOutDigest)
		}
	}
	if reply.ReceiptDigest != "" {
		wantReceipt := ComputeReceiptDigest(raw)
		gotReceipt, err := NormalizeSHA256(reply.ReceiptDigest)
		if err != nil || gotReceipt != wantReceipt {
			return AttestedReply{}, fmt.Errorf("%w: inner reply receipt_digest mismatch", ErrDigestMismatch)
		}
	}

	completedAt := a.now().UTC()
	if reply.Latency == 0 {
		reply.Latency = maxDuration(completedAt.Sub(startedAt), 0)
	}
	if reply.AttestedAt.IsZero() {
		reply.AttestedAt = completedAt
	}
	reply.InputDigest = wantInDigest
	reply.OutputDigest = wantOutDigest
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func (a *AuditedInvoker) verifyIdentityAndDomain(reply *AttestedReply) error {
	if reply.Model.ID != "" && reply.Model.ID != a.card.Identity.ID && reply.Model.ID != a.card.Identity.Name {
		return fmt.Errorf("%w: reply model %q != card %q", ErrModelMismatch, reply.Model.ID, a.card.Identity.ID)
	}
	if reply.Model.Name != "" && reply.Model.Name != a.card.Identity.Name && reply.Model.Name != a.card.Identity.ID {
		return fmt.Errorf("%w: reply model name %q != card %q", ErrModelMismatch, reply.Model.Name, a.card.Identity.Name)
	}
	if reply.Model.ID == "" {
		reply.Model = a.card.Identity
	} else {
		if reply.Model.Name == "" {
			reply.Model.Name = a.card.Identity.Name
		}
		if reply.Model.Version == "" {
			reply.Model.Version = a.card.Identity.Version
		}
		if reply.Model.Wrapper == "" {
			reply.Model.Wrapper = a.card.Identity.Wrapper
		}
		if reply.Model.WeightsDigest == "" {
			reply.Model.WeightsDigest = a.card.Identity.WeightsDigest
		}
	}

	cardDom := a.card.Domain.Normalize()
	repDom := reply.FailureDomain.Normalize()
	if repDom.Provider != "" && cardDom.Provider != "" && repDom.Provider != cardDom.Provider {
		return fmt.Errorf("%w: provider %q != %q", ErrDomainMismatch, reply.FailureDomain.Provider, a.card.Domain.Provider)
	}
	if repDom.ServiceEndpoint != "" && cardDom.ServiceEndpoint != "" && repDom.ServiceEndpoint != cardDom.ServiceEndpoint {
		return fmt.Errorf("%w: service_endpoint %q != %q", ErrDomainMismatch, reply.FailureDomain.ServiceEndpoint, a.card.Domain.ServiceEndpoint)
	}
	if repDom.ModelFamily != "" && cardDom.ModelFamily != "" && repDom.ModelFamily != cardDom.ModelFamily {
		return fmt.Errorf("%w: model_family %q != %q", ErrDomainMismatch, reply.FailureDomain.ModelFamily, a.card.Domain.ModelFamily)
	}
	if repDom.HostCluster != "" && cardDom.HostCluster != "" && repDom.HostCluster != cardDom.HostCluster {
		return fmt.Errorf("%w: host_cluster %q != %q", ErrDomainMismatch, reply.FailureDomain.HostCluster, a.card.Domain.HostCluster)
	}
	if reply.FailureDomain == (FailureDomain{}) {
		reply.FailureDomain = a.card.Domain
	}
	return nil
}

func (a *AuditedInvoker) commitUsageAndCheckBudgets(seq int, reply AttestedReply, startedAt time.Time) error {
	completedAt := a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.InputTokens += reply.Usage.InputTokens
	a.stats.OutputTokens += reply.Usage.OutputTokens
	a.stats.TotalTokens += reply.Usage.EffectiveTotal()
	a.stats.EstimatedUSD += reply.Usage.EstimatedUSD

	var budgetErr error
	switch {
	case a.policy.MaxInputTokens > 0 && reply.Usage.InputTokens > a.policy.MaxInputTokens:
		budgetErr = fmt.Errorf("%w: input_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.InputTokens, a.policy.MaxInputTokens)
	case a.policy.MaxOutputTokens > 0 && reply.Usage.OutputTokens > a.policy.MaxOutputTokens:
		budgetErr = fmt.Errorf("%w: output_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.OutputTokens, a.policy.MaxOutputTokens)
	case a.policy.MaxTotalTokensPerCall > 0 && reply.Usage.EffectiveTotal() > a.policy.MaxTotalTokensPerCall:
		budgetErr = fmt.Errorf("%w: call total_tokens %d > max %d", ErrBudgetExceeded, reply.Usage.EffectiveTotal(), a.policy.MaxTotalTokensPerCall)
	case a.policy.TotalTokenBudget > 0 && a.stats.TotalTokens > a.policy.TotalTokenBudget:
		budgetErr = fmt.Errorf("%w: cumulative total_tokens %d > budget %d", ErrBudgetExceeded, a.stats.TotalTokens, a.policy.TotalTokenBudget)
	case a.policy.MaxCostUSD > 0 && a.stats.EstimatedUSD > a.policy.MaxCostUSD+1e-12:
		budgetErr = fmt.Errorf("%w: cumulative cost $%.6f > budget $%.6f", ErrBudgetExceeded, a.stats.EstimatedUSD, a.policy.MaxCostUSD)
	}

	idx := seq - 1
	if idx >= 0 && idx < len(a.records) {
		a.records[idx].InputDigest = reply.InputDigest
		a.records[idx].OutputDigest = reply.OutputDigest
		a.records[idx].ReceiptDigest = reply.ReceiptDigest
		a.records[idx].Usage = reply.Usage
		a.records[idx].Latency = reply.Latency
		a.records[idx].CompletedAt = completedAt
		if budgetErr != nil {
			a.records[idx].Error = budgetErr.Error()
		}
	}
	if budgetErr != nil {
		a.stats.Failed++
		return budgetErr
	}
	a.stats.Succeeded++
	return nil
}

func maxDuration(d, floor time.Duration) time.Duration {
	if d < floor {
		return floor
	}
	return d
}
