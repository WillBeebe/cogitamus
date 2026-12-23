package model

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// DeterministicRule matches an Invocation deterministically to a scripted output.
type DeterministicRule struct {
	InputDigest    string          `json:"input_digest,omitempty"`
	PromptEquals   string          `json:"prompt_equals,omitempty"`
	PromptContains string          `json:"prompt_contains,omitempty"`
	Response       string          `json:"response"`
	ParsedJSON     json.RawMessage `json:"parsed_json,omitempty"`
	FinishReason   string          `json:"finish_reason,omitempty"`
	Usage          *TokenUsage     `json:"usage,omitempty"`
}

// DeterministicConfig configures a pure local DeterministicAdapter.
type DeterministicConfig struct {
	Card             ModelCard
	Rules            []DeterministicRule
	Responses        map[string]string
	Handler          func(ctx context.Context, inv Invocation) (AttestedReply, error)
	DefaultResponse  string
	FailOnUnmatched  bool
	SimulatedLatency time.Duration
	Now              func() time.Time
}

// DeterministicAdapter is a zero-network, reproducible synthetic ModelInvoker
// suitable for deterministic baselines, controls, and unit/simulation testing.
type DeterministicAdapter struct {
	card             ModelCard
	rules            []DeterministicRule
	responses        map[string]string
	handler          func(ctx context.Context, inv Invocation) (AttestedReply, error)
	defaultResponse  string
	failOnUnmatched  bool
	simulatedLatency time.Duration
	now              func() time.Time
}

// NewDeterministicAdapter constructs a DeterministicAdapter from cfg.
func NewDeterministicAdapter(cfg DeterministicConfig) (*DeterministicAdapter, error) {
	if err := cfg.Card.Validate(); err != nil {
		return nil, err
	}
	if cfg.SimulatedLatency < 0 {
		return nil, fmt.Errorf("%w: simulated_latency must be non-negative", ErrInvalidModelCard)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	rules := make([]DeterministicRule, len(cfg.Rules))
	for i, rule := range cfg.Rules {
		rules[i] = rule
		if rule.InputDigest != "" {
			norm, err := NormalizeSHA256(rule.InputDigest)
			if err != nil {
				return nil, err
			}
			rules[i].InputDigest = norm
		}
		if rule.ParsedJSON != nil {
			rules[i].ParsedJSON = slices.Clone(rule.ParsedJSON)
		}
	}
	var responses map[string]string
	if cfg.Responses != nil {
		responses = maps.Clone(cfg.Responses)
	}
	return &DeterministicAdapter{
		card:             normalizeCardIdentity(cfg.Card),
		rules:            rules,
		responses:        responses,
		handler:          cfg.Handler,
		defaultResponse:  cfg.DefaultResponse,
		failOnUnmatched:  cfg.FailOnUnmatched,
		simulatedLatency: cfg.SimulatedLatency,
		now:              now,
	}, nil
}

// Card returns a clone of the DeterministicAdapter's ModelCard.
func (d *DeterministicAdapter) Card() ModelCard {
	return d.card.Clone()
}

// Invoke deterministically computes an attested synthetic response for inv.
func (d *DeterministicAdapter) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	if err := ctx.Err(); err != nil {
		return AttestedReply{}, err
	}
	if d.card.Disabled {
		return AttestedReply{}, fmt.Errorf("%w: %s", ErrModelDisabled, d.card.Identity.ID)
	}
	if inv.Model != "" && inv.Model != d.card.Identity.ID && inv.Model != d.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: invocation targets %q, deterministic card is %q",
			ErrModelMismatch, inv.Model, d.card.Identity.ID)
	}

	inDigest, err := ComputeInputDigest(inv)
	if err != nil {
		return AttestedReply{}, err
	}

	if d.simulatedLatency > 0 {
		timer := time.NewTimer(d.simulatedLatency)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return AttestedReply{}, ctx.Err()
		}
	}

	var reply AttestedReply
	if d.handler != nil {
		reply, err = d.handler(ctx, inv.Clone())
		if err != nil {
			return AttestedReply{}, err
		}
	} else {
		reply, err = d.resolveScriptedReply(inv, inDigest)
		if err != nil {
			return AttestedReply{}, err
		}
	}

	if err := reply.Usage.Validate(); err != nil {
		return AttestedReply{}, err
	}
	if reply.Usage.InputTokens == 0 && reply.Usage.OutputTokens == 0 && reply.Usage.TotalTokens == 0 {
		reply.Usage = estimateDeterministicUsage(inv, reply.Text, d.card.CostPer1KTokens)
	} else {
		if reply.Usage.TotalTokens == 0 {
			reply.Usage.TotalTokens = reply.Usage.InputTokens + reply.Usage.OutputTokens
		}
		if reply.Usage.EstimatedUSD == 0 && d.card.CostPer1KTokens > 0 {
			reply.Usage.EstimatedUSD = float64(reply.Usage.EffectiveTotal()) / 1000.0 * d.card.CostPer1KTokens
		}
	}

	if reply.FinishReason == "" {
		reply.FinishReason = "stop"
	}
	if inv.RequireJSON || len(inv.JSONSchema) > 0 {
		if len(reply.ParsedJSON) == 0 {
			trimmed := strings.TrimSpace(reply.Text)
			if trimmed == "" || !json.Valid([]byte(trimmed)) {
				return AttestedReply{}, fmt.Errorf("%w: deterministic reply is not valid JSON", ErrInvalidResponse)
			}
			reply.ParsedJSON = json.RawMessage(trimmed)
		} else if !json.Valid(reply.ParsedJSON) {
			return AttestedReply{}, fmt.Errorf("%w: deterministic parsed_json is invalid JSON", ErrInvalidResponse)
		}
	}

	reply.Model = d.card.Identity
	reply.FailureDomain = d.card.Domain
	reply.Synthetic = true
	reply.InputDigest = inDigest
	reply.OutputDigest = ComputeOutputDigest(reply)
	if reply.Latency == 0 {
		reply.Latency = d.simulatedLatency
	}
	if reply.AttestedAt.IsZero() {
		reply.AttestedAt = d.now().UTC()
	}
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func (d *DeterministicAdapter) resolveScriptedReply(inv Invocation, inDigest string) (AttestedReply, error) {
	for _, rule := range d.rules {
		matched := false
		switch {
		case rule.InputDigest != "":
			matched = rule.InputDigest == inDigest
		case rule.PromptEquals != "":
			matched = inv.Prompt == rule.PromptEquals
		case rule.PromptContains != "":
			matched = strings.Contains(inv.Prompt, rule.PromptContains)
		}
		if matched {
			r := AttestedReply{
				Text:         rule.Response,
				ParsedJSON:   slices.Clone(rule.ParsedJSON),
				FinishReason: rule.FinishReason,
			}
			if r.Text == "" && len(r.ParsedJSON) > 0 {
				r.Text = string(r.ParsedJSON)
			}
			if rule.Usage != nil {
				r.Usage = *rule.Usage
			}
			return r, nil
		}
	}
	if text, ok := d.responses[inv.Prompt]; ok {
		return AttestedReply{Text: text}, nil
	}
	if d.failOnUnmatched {
		return AttestedReply{}, fmt.Errorf("%w: no deterministic rule matched %s", ErrModelNotFound, inDigest)
	}
	if d.defaultResponse != "" {
		return AttestedReply{Text: d.defaultResponse}, nil
	}
	short := strings.TrimPrefix(inDigest, "sha256:")
	if len(short) > 12 {
		short = short[:12]
	}
	if inv.RequireJSON || len(inv.JSONSchema) > 0 {
		payload := fmt.Sprintf(`{"model":%q,"synthetic":true,"digest":%q}`, d.card.Identity.ID, short)
		return AttestedReply{
			Text:       payload,
			ParsedJSON: json.RawMessage(payload),
		}, nil
	}
	return AttestedReply{
		Text: fmt.Sprintf("deterministic:%s:%s", d.card.Identity.ID, short),
	}, nil
}

func estimateDeterministicUsage(inv Invocation, outText string, costPer1K float64) TokenUsage {
	inChars := len(inv.SystemPrompt) + len(inv.Prompt)
	for _, m := range inv.Messages {
		inChars += len(m.Role) + len(m.Content)
	}
	inTokens := max(1, (inChars+3)/4) + len(inv.Media)*64
	outTokens := max(1, (len(outText)+3)/4)
	total := inTokens + outTokens
	var usd float64
	if costPer1K > 0 {
		usd = float64(total) / 1000.0 * costPer1K
	}
	return TokenUsage{
		InputTokens:  inTokens,
		OutputTokens: outTokens,
		TotalTokens:  total,
		EstimatedUSD: usd,
	}
}
