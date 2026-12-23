// Package model provides pure Go standard-library abstractions for resilient
// multi-model invocation without external provider SDKs.
//
// The package is organized into four provider-agnostic layers:
//   - Layer 1: Core contracts (Capability, FailureDomain, ModelRequirement,
//     MediaInput, Invocation, TokenUsage, AttestedReply, ModelInvoker) and
//     canonical SHA-256 input/output attestation digests.
//   - Layer 2: Directory and fail-closed diversity selection (ModelIdentity,
//     ModelCard, ModelDirectory).
//   - Layer 3: Audited enforcement (AuditedInvoker) for deadlines, token/cost
//     budgets, and SHA-256 input/output attestation.
//   - Layer 4: Thin stdlib adapters (ReplayAdapter, DeterministicAdapter,
//     OpenAICompatAdapter, ComlinkRemoteAdapter).
package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	// ErrInvalidInvocation indicates a malformed or incomplete model invocation.
	ErrInvalidInvocation = errors.New("model: invalid invocation")
	// ErrInvalidModelCard indicates a malformed ModelCard registration.
	ErrInvalidModelCard = errors.New("model: invalid model card")
	// ErrInvalidRequirement indicates an invalid ModelRequirement.
	ErrInvalidRequirement = errors.New("model: invalid model requirement")
	// ErrDuplicateModel indicates a ModelIdentity.ID is already registered.
	ErrDuplicateModel = errors.New("model: duplicate model identity")
	// ErrModelNotFound indicates no registered model satisfies the lookup or requirement.
	ErrModelNotFound = errors.New("model: model not found")
	// ErrModelDisabled indicates a target model is marked disabled.
	ErrModelDisabled = errors.New("model: model disabled")
	// ErrModelMismatch indicates the invoked or replied model differs from the bound ModelCard.
	ErrModelMismatch = errors.New("model: model identity mismatch")
	// ErrDomainMismatch indicates the reply FailureDomain contradicts the bound ModelCard.
	ErrDomainMismatch = errors.New("model: failure domain mismatch")
	// ErrNoDiverseFailureDomain indicates candidates share Provider, ServiceEndpoint,
	// ModelFamily, or HostCluster (or omit required FailureDomain fields).
	ErrNoDiverseFailureDomain = errors.New("model: no diverse failure domain available")
	// ErrBudgetExceeded indicates a call, token, or cost limit was exceeded.
	ErrBudgetExceeded = errors.New("model: budget exceeded")
	// ErrDigestMismatch indicates a failed SHA-256 integrity or attestation check.
	ErrDigestMismatch = errors.New("model: sha256 digest mismatch")
	// ErrReplayCacheMiss indicates ReplayAdapter had no recorded entry for the input digest.
	ErrReplayCacheMiss = errors.New("model: replay cache miss")
	// ErrInvalidResponse indicates a malformed or schema-violating adapter response.
	ErrInvalidResponse = errors.New("model: invalid model response")
	// ErrRemoteInvocation indicates a remote Comlink endpoint returned an error.
	ErrRemoteInvocation = errors.New("model: remote invocation failed")
)

// Capability identifies a discrete model capability required or advertised.
type Capability string

const (
	CapabilityText              Capability = "text"
	CapabilityVision            Capability = "vision"
	CapabilityAudio             Capability = "audio"
	CapabilityStructuredJSON    Capability = "structured_json"
	CapabilityDeterministicSeed Capability = "deterministic_seed"
	CapabilityToolUse           Capability = "tool_use"
)

// FailureDomain identifies the shared physical and logical dependencies of a
// model deployment so diversity selection can fail closed on shared failure modes.
type FailureDomain struct {
	Provider        string `json:"provider"`
	ServiceEndpoint string `json:"service_endpoint"`
	ModelFamily     string `json:"model_family"`
	HostCluster     string `json:"host_cluster"`
	Region          string `json:"region,omitempty"`
	Wrapper         string `json:"wrapper,omitempty"`
}

// Normalize returns a copy of d with trimmed/canonicalized fields for comparison.
func (d FailureDomain) Normalize() FailureDomain {
	return FailureDomain{
		Provider:        normalizeToken(d.Provider),
		ServiceEndpoint: normalizeEndpoint(d.ServiceEndpoint),
		ModelFamily:     normalizeToken(d.ModelFamily),
		HostCluster:     normalizeToken(d.HostCluster),
		Region:          normalizeToken(d.Region),
		Wrapper:         normalizeToken(d.Wrapper),
	}
}

// ValidateForDiversity verifies that all four mandatory failure-domain axes
// are non-empty. Missing dimensions fail closed.
func (d FailureDomain) ValidateForDiversity() error {
	n := d.Normalize()
	if n.Provider == "" {
		return fmt.Errorf("%w: missing provider", ErrNoDiverseFailureDomain)
	}
	if n.ServiceEndpoint == "" {
		return fmt.Errorf("%w: missing service_endpoint", ErrNoDiverseFailureDomain)
	}
	if n.ModelFamily == "" {
		return fmt.Errorf("%w: missing model_family", ErrNoDiverseFailureDomain)
	}
	if n.HostCluster == "" {
		return fmt.Errorf("%w: missing host_cluster", ErrNoDiverseFailureDomain)
	}
	return nil
}

// ConflictsWith reports whether d and other fail closed on diversity.
// Two domains conflict if either omits any mandatory axis or if they share
// Provider, ServiceEndpoint, ModelFamily, or HostCluster.
func (d FailureDomain) ConflictsWith(other FailureDomain) (string, bool) {
	if err := d.ValidateForDiversity(); err != nil {
		return err.Error(), true
	}
	if err := other.ValidateForDiversity(); err != nil {
		return err.Error(), true
	}
	a, b := d.Normalize(), other.Normalize()
	switch {
	case a.Provider == b.Provider:
		return "shared provider: " + a.Provider, true
	case a.ServiceEndpoint == b.ServiceEndpoint:
		return "shared service_endpoint: " + a.ServiceEndpoint, true
	case a.ModelFamily == b.ModelFamily:
		return "shared model_family: " + a.ModelFamily, true
	case a.HostCluster == b.HostCluster:
		return "shared host_cluster: " + a.HostCluster, true
	default:
		return "", false
	}
}

func normalizeToken(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizeEndpoint(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err == nil && u.Scheme != "" && u.Host != "" {
		scheme := strings.ToLower(u.Scheme)
		host := strings.ToLower(u.Host)
		if scheme == "http" && strings.HasSuffix(host, ":80") {
			host = strings.TrimSuffix(host, ":80")
		} else if scheme == "https" && strings.HasSuffix(host, ":443") {
			host = strings.TrimSuffix(host, ":443")
		}
		path := strings.TrimRight(u.Path, "/")
		norm := scheme + "://" + host + path
		if u.RawQuery != "" {
			norm += "?" + u.RawQuery
		}
		return norm
	}
	return strings.ToLower(strings.TrimRight(trimmed, "/"))
}

// ModelRequirement constrains which registered ModelCard entries are eligible.
type ModelRequirement struct {
	Capabilities       []Capability  `json:"capabilities,omitempty"`
	MinContextTokens   int           `json:"min_context_tokens,omitempty"`
	MinOutputTokens    int           `json:"min_output_tokens,omitempty"`
	RequireJSON        bool          `json:"require_json,omitempty"`
	RequireSeedSupport bool          `json:"require_seed_support,omitempty"`
	MaxCostPer1KTokens float64       `json:"max_cost_per_1k_tokens,omitempty"`
	MaxLatency         time.Duration `json:"max_latency,omitempty"`
	AllowedProviders   []string      `json:"allowed_providers,omitempty"`
	ExcludedProviders  []string      `json:"excluded_providers,omitempty"`
	ExcludedFamilies   []string      `json:"excluded_families,omitempty"`
	ExcludedEndpoints  []string      `json:"excluded_endpoints,omitempty"`
	ExcludedClusters   []string      `json:"excluded_clusters,omitempty"`
	RequireLocal       bool          `json:"require_local,omitempty"`
	PreferLocal        bool          `json:"prefer_local,omitempty"`
}

// Validate checks that requirement constraints are well-formed.
func (r ModelRequirement) Validate() error {
	if r.MinContextTokens < 0 || r.MinOutputTokens < 0 {
		return fmt.Errorf("%w: token bounds must be non-negative", ErrInvalidRequirement)
	}
	if r.MaxCostPer1KTokens < 0 || math.IsNaN(r.MaxCostPer1KTokens) || math.IsInf(r.MaxCostPer1KTokens, 0) {
		return fmt.Errorf("%w: max_cost_per_1k_tokens must be finite and non-negative", ErrInvalidRequirement)
	}
	if r.MaxLatency < 0 {
		return fmt.Errorf("%w: max_latency must be non-negative", ErrInvalidRequirement)
	}
	for _, c := range r.Capabilities {
		if strings.TrimSpace(string(c)) == "" {
			return fmt.Errorf("%w: empty capability", ErrInvalidRequirement)
		}
	}
	return nil
}

// MediaInput represents an image or audio input attached to an Invocation.
type MediaInput struct {
	Kind     string `json:"kind"`
	MIMEType string `json:"mime_type"`
	Data     []byte `json:"data,omitempty"`
	URI      string `json:"uri,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Label    string `json:"label,omitempty"`
}

// Clone returns a deep copy of m.
func (m MediaInput) Clone() MediaInput {
	cp := m
	cp.Data = bytes.Clone(m.Data)
	return cp
}

// EffectiveSHA256 verifies and returns the canonical "sha256:<hex>" digest of m.
// If Data is populated and SHA256 is set, they must match or ErrDigestMismatch is returned.
func (m MediaInput) EffectiveSHA256() (string, error) {
	var declared string
	if strings.TrimSpace(m.SHA256) != "" {
		norm, err := NormalizeSHA256(m.SHA256)
		if err != nil {
			return "", fmt.Errorf("%w: invalid media sha256 %q: %v", ErrDigestMismatch, m.SHA256, err)
		}
		declared = norm
	}
	if len(m.Data) > 0 {
		actual := hashBytes(m.Data)
		if declared != "" && declared != actual {
			return "", fmt.Errorf("%w: media %q declared %s, got %s", ErrDigestMismatch, m.Label, declared, actual)
		}
		return actual, nil
	}
	return declared, nil
}

// Message represents a single role-attributed message in an Invocation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Invocation is the provider-agnostic request passed to any ModelInvoker.
type Invocation struct {
	Model           string            `json:"model,omitempty"`
	SystemPrompt    string            `json:"system_prompt,omitempty"`
	Messages        []Message         `json:"messages,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	Media           []MediaInput      `json:"media,omitempty"`
	Temperature     *float64          `json:"temperature,omitempty"`
	Seed            *int64            `json:"seed,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	RequireJSON     bool              `json:"require_json,omitempty"`
	JSONSchema      json.RawMessage   `json:"json_schema,omitempty"`
	StopSequences   []string          `json:"stop_sequences,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// Clone returns a deep copy of inv.
func (inv Invocation) Clone() Invocation {
	cp := inv
	cp.Messages = slices.Clone(inv.Messages)
	if inv.Media != nil {
		cp.Media = make([]MediaInput, len(inv.Media))
		for i, m := range inv.Media {
			cp.Media[i] = m.Clone()
		}
	}
	if inv.Temperature != nil {
		t := *inv.Temperature
		cp.Temperature = &t
	}
	if inv.Seed != nil {
		s := *inv.Seed
		cp.Seed = &s
	}
	cp.JSONSchema = bytes.Clone(inv.JSONSchema)
	cp.StopSequences = slices.Clone(inv.StopSequences)
	if inv.Metadata != nil {
		cp.Metadata = maps.Clone(inv.Metadata)
	}
	return cp
}

// Validate checks that inv has at least one prompt/message/media input and
// valid parameters and media digests.
func (inv Invocation) Validate() error {
	if strings.TrimSpace(inv.Prompt) == "" && len(inv.Messages) == 0 && len(inv.Media) == 0 {
		return fmt.Errorf("%w: prompt, messages, or media required", ErrInvalidInvocation)
	}
	for i, msg := range inv.Messages {
		if strings.TrimSpace(msg.Role) == "" {
			return fmt.Errorf("%w: messages[%d] missing role", ErrInvalidInvocation, i)
		}
	}
	if inv.Temperature != nil {
		t := *inv.Temperature
		if math.IsNaN(t) || math.IsInf(t, 0) || t < 0 {
			return fmt.Errorf("%w: temperature must be finite and non-negative", ErrInvalidInvocation)
		}
	}
	if inv.MaxOutputTokens < 0 {
		return fmt.Errorf("%w: max_output_tokens must be non-negative", ErrInvalidInvocation)
	}
	if len(inv.JSONSchema) > 0 && !json.Valid(inv.JSONSchema) {
		return fmt.Errorf("%w: json_schema is not valid JSON", ErrInvalidInvocation)
	}
	for i, m := range inv.Media {
		if len(m.Data) == 0 && strings.TrimSpace(m.URI) == "" && strings.TrimSpace(m.SHA256) == "" {
			return fmt.Errorf("%w: media[%d] requires data, uri, or sha256", ErrInvalidInvocation, i)
		}
		if _, err := m.EffectiveSHA256(); err != nil {
			return err
		}
	}
	return nil
}

// Digest returns the canonical SHA-256 attestation digest ("sha256:<hex>") of inv.
func (inv Invocation) Digest() (string, error) {
	return ComputeInputDigest(inv)
}

// TokenUsage records token accounting and estimated USD expenditure for one invocation.
type TokenUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
	EstimatedUSD float64 `json:"estimated_usd,omitempty"`
}

// EffectiveTotal returns TotalTokens when positive, otherwise InputTokens+OutputTokens.
func (u TokenUsage) EffectiveTotal() int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.InputTokens + u.OutputTokens
}

// Validate verifies token counts and estimated cost are non-negative and finite.
func (u TokenUsage) Validate() error {
	if u.InputTokens < 0 || u.OutputTokens < 0 || u.TotalTokens < 0 {
		return fmt.Errorf("%w: negative token counts", ErrInvalidResponse)
	}
	if u.TotalTokens > 0 && u.TotalTokens < u.InputTokens+u.OutputTokens {
		return fmt.Errorf("%w: total_tokens (%d) < input+output (%d)", ErrInvalidResponse, u.TotalTokens, u.InputTokens+u.OutputTokens)
	}
	if u.EstimatedUSD < 0 || math.IsNaN(u.EstimatedUSD) || math.IsInf(u.EstimatedUSD, 0) {
		return fmt.Errorf("%w: invalid estimated_usd", ErrInvalidResponse)
	}
	return nil
}

// Add returns the component-wise sum of u and other.
func (u TokenUsage) Add(other TokenUsage) TokenUsage {
	return TokenUsage{
		InputTokens:  u.InputTokens + other.InputTokens,
		OutputTokens: u.OutputTokens + other.OutputTokens,
		TotalTokens:  u.EffectiveTotal() + other.EffectiveTotal(),
		EstimatedUSD: u.EstimatedUSD + other.EstimatedUSD,
	}
}

// AttestedReply holds the model response along with cryptographic SHA-256
// commitments to the canonical input and output.
type AttestedReply struct {
	Model         ModelIdentity     `json:"model"`
	FailureDomain FailureDomain     `json:"failure_domain"`
	Text          string            `json:"text"`
	ParsedJSON    json.RawMessage   `json:"parsed_json,omitempty"`
	Usage         TokenUsage        `json:"usage"`
	FinishReason  string            `json:"finish_reason,omitempty"`
	InputDigest   string            `json:"input_digest"`
	OutputDigest  string            `json:"output_digest"`
	ReceiptDigest string            `json:"receipt_digest,omitempty"`
	Latency       time.Duration     `json:"latency"`
	AttestedAt    time.Time         `json:"attested_at"`
	Synthetic     bool              `json:"synthetic,omitempty"`
	Replayed      bool              `json:"replayed,omitempty"`
	ProviderRawID string            `json:"provider_raw_id,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

// Clone returns a deep copy of r.
func (r AttestedReply) Clone() AttestedReply {
	cp := r
	cp.ParsedJSON = bytes.Clone(r.ParsedJSON)
	if r.Metadata != nil {
		cp.Metadata = maps.Clone(r.Metadata)
	}
	return cp
}

// ModelInvoker executes a provider-agnostic Invocation and returns an AttestedReply.
type ModelInvoker interface {
	Invoke(ctx context.Context, inv Invocation) (AttestedReply, error)
}

// ModelInvokerFunc adapts a function to the ModelInvoker interface.
type ModelInvokerFunc func(ctx context.Context, inv Invocation) (AttestedReply, error)

// Invoke calls f(ctx, inv).
func (f ModelInvokerFunc) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	return f(ctx, inv)
}

// NormalizeSHA256 parses either "<64-hex>" or "sha256:<64-hex>" and returns the
// canonical lowercase "sha256:<64-hex>" representation.
func NormalizeSHA256(s string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	trimmed = strings.TrimPrefix(trimmed, "sha256:")
	raw, err := hex.DecodeString(trimmed)
	if err != nil || len(raw) != sha256.Size {
		return "", fmt.Errorf("%w: invalid sha256 digest %q", ErrDigestMismatch, s)
	}
	return "sha256:" + hex.EncodeToString(raw), nil
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func compactJSONOrRaw(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err == nil {
		return buf.String()
	}
	return string(trimmed)
}

type canonicalMedia struct {
	Kind     string `json:"kind"`
	MIMEType string `json:"mime_type"`
	URI      string `json:"uri,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Label    string `json:"label,omitempty"`
}

type canonicalInput struct {
	Model           string            `json:"model,omitempty"`
	SystemPrompt    string            `json:"system_prompt,omitempty"`
	Messages        []Message         `json:"messages,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	Media           []canonicalMedia  `json:"media,omitempty"`
	Temperature     *float64          `json:"temperature,omitempty"`
	Seed            *int64            `json:"seed,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	RequireJSON     bool              `json:"require_json,omitempty"`
	JSONSchema      string            `json:"json_schema,omitempty"`
	StopSequences   []string          `json:"stop_sequences,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// ComputeInputDigest computes the deterministic SHA-256 digest ("sha256:<hex>")
// over the canonical semantic fields and verified media digests of inv.
func ComputeInputDigest(inv Invocation) (string, error) {
	if err := inv.Validate(); err != nil {
		return "", err
	}
	var tempPtr *float64
	if inv.Temperature != nil {
		t := *inv.Temperature
		if t == 0 {
			t = 0 // collapse -0.0 to +0.0
		}
		tempPtr = &t
	}
	var media []canonicalMedia
	if len(inv.Media) > 0 {
		media = make([]canonicalMedia, len(inv.Media))
		for i, m := range inv.Media {
			sum, err := m.EffectiveSHA256()
			if err != nil {
				return "", err
			}
			media[i] = canonicalMedia{
				Kind:     strings.TrimSpace(m.Kind),
				MIMEType: strings.TrimSpace(m.MIMEType),
				URI:      strings.TrimSpace(m.URI),
				SHA256:   sum,
				Label:    strings.TrimSpace(m.Label),
			}
		}
	}
	payload := canonicalInput{
		Model:           strings.TrimSpace(inv.Model),
		SystemPrompt:    inv.SystemPrompt,
		Messages:        inv.Messages,
		Prompt:          inv.Prompt,
		Media:           media,
		Temperature:     tempPtr,
		Seed:            inv.Seed,
		MaxOutputTokens: inv.MaxOutputTokens,
		RequireJSON:     inv.RequireJSON,
		JSONSchema:      compactJSONOrRaw(inv.JSONSchema),
		StopSequences:   inv.StopSequences,
		Metadata:        inv.Metadata,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: marshal canonical input: %v", ErrInvalidInvocation, err)
	}
	h := sha256.New()
	h.Write([]byte("cogitamus/resilience/model/input/v1\x00"))
	h.Write(encoded)
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

type canonicalOutput struct {
	Text         string `json:"text"`
	ParsedJSON   string `json:"parsed_json,omitempty"`
	FinishReason string `json:"finish_reason,omitempty"`
}

// ComputeOutputDigest computes the deterministic SHA-256 commitment ("sha256:<hex>")
// over the canonical model output fields (Text, ParsedJSON, FinishReason).
func ComputeOutputDigest(reply AttestedReply) string {
	payload := canonicalOutput{
		Text:         reply.Text,
		ParsedJSON:   compactJSONOrRaw(reply.ParsedJSON),
		FinishReason: reply.FinishReason,
	}
	encoded, _ := json.Marshal(payload)
	h := sha256.New()
	h.Write([]byte("cogitamus/resilience/model/output/v1\x00"))
	h.Write(encoded)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

type canonicalReceipt struct {
	Model         ModelIdentity     `json:"model"`
	FailureDomain FailureDomain     `json:"failure_domain"`
	InputDigest   string            `json:"input_digest"`
	OutputDigest  string            `json:"output_digest"`
	Usage         TokenUsage        `json:"usage"`
	FinishReason  string            `json:"finish_reason,omitempty"`
	Synthetic     bool              `json:"synthetic,omitempty"`
	Replayed      bool              `json:"replayed,omitempty"`
	ProviderRawID string            `json:"provider_raw_id,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	AttestedAt    string            `json:"attested_at,omitempty"`
}

// ComputeReceiptDigest computes a SHA-256 commitment ("sha256:<hex>") over the
// full attested reply metadata and input/output digests.
func ComputeReceiptDigest(reply AttestedReply) string {
	var ts string
	if !reply.AttestedAt.IsZero() {
		ts = reply.AttestedAt.UTC().Format(time.RFC3339Nano)
	}
	payload := canonicalReceipt{
		Model:         reply.Model,
		FailureDomain: reply.FailureDomain.Normalize(),
		InputDigest:   reply.InputDigest,
		OutputDigest:  reply.OutputDigest,
		Usage:         reply.Usage,
		FinishReason:  reply.FinishReason,
		Synthetic:     reply.Synthetic,
		Replayed:      reply.Replayed,
		ProviderRawID: reply.ProviderRawID,
		Metadata:      reply.Metadata,
		AttestedAt:    ts,
	}
	encoded, _ := json.Marshal(payload)
	h := sha256.New()
	h.Write([]byte("cogitamus/resilience/model/receipt/v1\x00"))
	h.Write(encoded)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// VerifyAttestation checks that reply's InputDigest and OutputDigest are present
// and match the canonical SHA-256 hashes of inv and reply.
func VerifyAttestation(inv Invocation, reply AttestedReply) error {
	wantIn, err := ComputeInputDigest(inv)
	if err != nil {
		return err
	}
	gotIn, err := NormalizeSHA256(reply.InputDigest)
	if err != nil {
		return fmt.Errorf("%w: reply input_digest: %v", ErrDigestMismatch, err)
	}
	if gotIn != wantIn {
		return fmt.Errorf("%w: input_digest want %s, got %s", ErrDigestMismatch, wantIn, gotIn)
	}
	wantOut := ComputeOutputDigest(reply)
	gotOut, err := NormalizeSHA256(reply.OutputDigest)
	if err != nil {
		return fmt.Errorf("%w: reply output_digest: %v", ErrDigestMismatch, err)
	}
	if gotOut != wantOut {
		return fmt.Errorf("%w: output_digest want %s, got %s", ErrDigestMismatch, wantOut, gotOut)
	}
	if reply.ReceiptDigest != "" {
		wantReceipt := ComputeReceiptDigest(reply)
		gotReceipt, err := NormalizeSHA256(reply.ReceiptDigest)
		if err != nil || gotReceipt != wantReceipt {
			return fmt.Errorf("%w: receipt_digest mismatch", ErrDigestMismatch)
		}
	}
	return nil
}
