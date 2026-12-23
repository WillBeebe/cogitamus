package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const ComlinkModelProtocolV1 = "comlink-model/v1"

// RemoteInvocationRequest is the wire-level JSON envelope sent over a
// RemoteTransport to a Comlink handset or remote model worker.
type RemoteInvocationRequest struct {
	ProtocolVersion string        `json:"protocol_version"`
	PeerID          string        `json:"peer_id,omitempty"`
	Model           ModelIdentity `json:"model"`
	Invocation      Invocation    `json:"invocation"`
	InputDigest     string        `json:"input_digest"`
	DeadlineUTC     *time.Time    `json:"deadline_utc,omitempty"`
}

// RemoteInvocationResponse is the attested envelope returned by a remote endpoint.
type RemoteInvocationResponse struct {
	ProtocolVersion string        `json:"protocol_version"`
	PeerID          string        `json:"peer_id,omitempty"`
	Reply           AttestedReply `json:"reply"`
	Error           string        `json:"error,omitempty"`
	ErrorCode       string        `json:"error_code,omitempty"`
}

// RemoteTransport is the pure stdlib transport interface for ComlinkRemoteAdapter.
// Callers may back it with Comlink Fari/RPC, loopback TCP/HTTP, or test mocks.
type RemoteTransport interface {
	RoundTrip(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error)
}

// RemoteTransportFunc adapts a function to the RemoteTransport interface.
type RemoteTransportFunc func(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error)

// RoundTrip invokes f(ctx, req).
func (f RemoteTransportFunc) RoundTrip(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error) {
	return f(ctx, req)
}

// ComlinkRemoteConfig configures a ComlinkRemoteAdapter.
type ComlinkRemoteConfig struct {
	Card           ModelCard
	Transport      RemoteTransport
	ExpectedPeerID string
	Now            func() time.Time
}

// ComlinkRemoteAdapter dispatches model invocations over a stdlib RemoteTransport
// and verifies peer identity, failure-domain consistency, and SHA-256 attestations
// fail-closed.
type ComlinkRemoteAdapter struct {
	card           ModelCard
	transport      RemoteTransport
	expectedPeerID string
	now            func() time.Time
}

// NewComlinkRemoteAdapter validates cfg and constructs a ComlinkRemoteAdapter.
func NewComlinkRemoteAdapter(cfg ComlinkRemoteConfig) (*ComlinkRemoteAdapter, error) {
	if err := cfg.Card.Validate(); err != nil {
		return nil, err
	}
	if cfg.Transport == nil {
		return nil, fmt.Errorf("%w: remote transport is nil", ErrInvalidModelCard)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &ComlinkRemoteAdapter{
		card:           normalizeCardIdentity(cfg.Card),
		transport:      cfg.Transport,
		expectedPeerID: strings.TrimSpace(cfg.ExpectedPeerID),
		now:            now,
	}, nil
}

// Card returns a clone of the ComlinkRemoteAdapter's ModelCard.
func (c *ComlinkRemoteAdapter) Card() ModelCard {
	return c.card.Clone()
}

// Invoke sends inv over c.transport and verifies the returned AttestedReply.
func (c *ComlinkRemoteAdapter) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	if err := ctx.Err(); err != nil {
		return AttestedReply{}, err
	}
	if c.card.Disabled {
		return AttestedReply{}, fmt.Errorf("%w: %s", ErrModelDisabled, c.card.Identity.ID)
	}
	if inv.Model != "" && inv.Model != c.card.Identity.ID && inv.Model != c.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: invocation targets %q, remote card is %q",
			ErrModelMismatch, inv.Model, c.card.Identity.ID)
	}

	prepared := inv.Clone()
	inDigest, err := ComputeInputDigest(prepared)
	if err != nil {
		return AttestedReply{}, err
	}

	req := RemoteInvocationRequest{
		ProtocolVersion: ComlinkModelProtocolV1,
		PeerID:          c.expectedPeerID,
		Model:           c.card.Identity,
		Invocation:      prepared,
		InputDigest:     inDigest,
	}
	if deadline, ok := ctx.Deadline(); ok {
		utc := deadline.UTC()
		req.DeadlineUTC = &utc
	}

	startedAt := c.now().UTC()
	resp, err := c.transport.RoundTrip(ctx, req)
	if err != nil {
		return AttestedReply{}, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return AttestedReply{}, ctxErr
	}

	if resp.ProtocolVersion != "" && resp.ProtocolVersion != ComlinkModelProtocolV1 {
		return AttestedReply{}, fmt.Errorf("%w: unsupported protocol_version %q", ErrRemoteInvocation, resp.ProtocolVersion)
	}
	if c.expectedPeerID != "" && strings.TrimSpace(resp.PeerID) != c.expectedPeerID {
		return AttestedReply{}, fmt.Errorf("%w: peer_id %q != expected %q", ErrRemoteInvocation, resp.PeerID, c.expectedPeerID)
	}
	if resp.Error != "" {
		if resp.ErrorCode != "" {
			return AttestedReply{}, fmt.Errorf("%w: [%s] %s", ErrRemoteInvocation, resp.ErrorCode, resp.Error)
		}
		return AttestedReply{}, fmt.Errorf("%w: %s", ErrRemoteInvocation, resp.Error)
	}

	reply := resp.Reply.Clone()
	if err := reply.Usage.Validate(); err != nil {
		return AttestedReply{}, err
	}
	if reply.Usage.TotalTokens == 0 {
		reply.Usage.TotalTokens = reply.Usage.InputTokens + reply.Usage.OutputTokens
	}
	if reply.Usage.EstimatedUSD == 0 && c.card.CostPer1KTokens > 0 {
		reply.Usage.EstimatedUSD = float64(reply.Usage.EffectiveTotal()) / 1000.0 * c.card.CostPer1KTokens
	}

	if reply.Model.ID != "" && reply.Model.ID != c.card.Identity.ID && reply.Model.ID != c.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: remote reply model %q != card %q", ErrModelMismatch, reply.Model.ID, c.card.Identity.ID)
	}
	if reply.Model.ID == "" {
		reply.Model = c.card.Identity
	}
	if err := verifyRemoteDomain(c.card.Domain, reply.FailureDomain); err != nil {
		return AttestedReply{}, err
	}
	if reply.FailureDomain == (FailureDomain{}) {
		reply.FailureDomain = c.card.Domain
	}

	if prepared.RequireJSON || len(prepared.JSONSchema) > 0 {
		if len(reply.ParsedJSON) == 0 {
			trimmed := strings.TrimSpace(reply.Text)
			if trimmed == "" || !json.Valid([]byte(trimmed)) {
				return AttestedReply{}, fmt.Errorf("%w: remote reply is not valid JSON", ErrInvalidResponse)
			}
			reply.ParsedJSON = json.RawMessage(trimmed)
		} else if !json.Valid(reply.ParsedJSON) {
			return AttestedReply{}, fmt.Errorf("%w: remote parsed_json is invalid JSON", ErrInvalidResponse)
		}
	}

	// Fail closed unless the remote peer returns matching SHA-256 attestations.
	gotIn, err := NormalizeSHA256(reply.InputDigest)
	if err != nil || gotIn != inDigest {
		return AttestedReply{}, fmt.Errorf("%w: remote input_digest %q != %s", ErrDigestMismatch, reply.InputDigest, inDigest)
	}
	wantOut := ComputeOutputDigest(reply)
	gotOut, err := NormalizeSHA256(reply.OutputDigest)
	if err != nil || gotOut != wantOut {
		return AttestedReply{}, fmt.Errorf("%w: remote output_digest %q != %s", ErrDigestMismatch, reply.OutputDigest, wantOut)
	}
	if reply.ReceiptDigest != "" {
		wantReceipt := ComputeReceiptDigest(resp.Reply)
		gotReceipt, err := NormalizeSHA256(reply.ReceiptDigest)
		if err != nil || gotReceipt != wantReceipt {
			return AttestedReply{}, fmt.Errorf("%w: remote receipt_digest mismatch", ErrDigestMismatch)
		}
	}

	reply.InputDigest = inDigest
	reply.OutputDigest = wantOut
	if reply.Latency == 0 {
		reply.Latency = maxDuration(c.now().UTC().Sub(startedAt), 0)
	}
	if reply.AttestedAt.IsZero() {
		reply.AttestedAt = c.now().UTC()
	}
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func verifyRemoteDomain(expected, actual FailureDomain) error {
	exp := expected.Normalize()
	act := actual.Normalize()
	if act.Provider != "" && exp.Provider != "" && act.Provider != exp.Provider {
		return fmt.Errorf("%w: remote provider %q != %q", ErrDomainMismatch, actual.Provider, expected.Provider)
	}
	if act.ServiceEndpoint != "" && exp.ServiceEndpoint != "" && act.ServiceEndpoint != exp.ServiceEndpoint {
		return fmt.Errorf("%w: remote service_endpoint %q != %q", ErrDomainMismatch, actual.ServiceEndpoint, expected.ServiceEndpoint)
	}
	if act.ModelFamily != "" && exp.ModelFamily != "" && act.ModelFamily != exp.ModelFamily {
		return fmt.Errorf("%w: remote model_family %q != %q", ErrDomainMismatch, actual.ModelFamily, expected.ModelFamily)
	}
	if act.HostCluster != "" && exp.HostCluster != "" && act.HostCluster != exp.HostCluster {
		return fmt.Errorf("%w: remote host_cluster %q != %q", ErrDomainMismatch, actual.HostCluster, expected.HostCluster)
	}
	return nil
}

// ComlinkHTTPTransport implements RemoteTransport over stdlib net/http JSON RPC,
// suitable for loopback testing and local Comlink bridge endpoints.
type ComlinkHTTPTransport struct {
	endpointURL      string
	client           *http.Client
	maxResponseBytes int64
}

// NewComlinkHTTPTransport builds a stdlib HTTP RemoteTransport pointing at endpointURL.
func NewComlinkHTTPTransport(endpointURL string, client *http.Client) (*ComlinkHTTPTransport, error) {
	u, err := url.Parse(strings.TrimSpace(endpointURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: invalid comlink endpoint URL %q", ErrInvalidModelCard, endpointURL)
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &ComlinkHTTPTransport{
		endpointURL:      strings.TrimSpace(endpointURL),
		client:           client,
		maxResponseBytes: defaultMaxResponseBytes,
	}, nil
}

// RoundTrip sends req as an HTTP POST JSON request and decodes RemoteInvocationResponse.
func (t *ComlinkHTTPTransport) RoundTrip(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return RemoteInvocationResponse{}, fmt.Errorf("%w: marshal remote request: %v", ErrInvalidInvocation, err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpointURL, bytes.NewReader(payload))
	if err != nil {
		return RemoteInvocationResponse{}, fmt.Errorf("%w: build remote http request: %v", ErrInvalidInvocation, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := t.client.Do(httpReq)
	if err != nil {
		return RemoteInvocationResponse{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, t.maxResponseBytes+1))
	if err != nil {
		return RemoteInvocationResponse{}, fmt.Errorf("%w: read remote response: %v", ErrRemoteInvocation, err)
	}
	if int64(len(body)) > t.maxResponseBytes {
		return RemoteInvocationResponse{}, fmt.Errorf("%w: remote response exceeded %d bytes", ErrInvalidResponse, t.maxResponseBytes)
	}

	var decoded RemoteInvocationResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return RemoteInvocationResponse{}, fmt.Errorf("%w: http %d: %s", ErrRemoteInvocation, resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return RemoteInvocationResponse{}, fmt.Errorf("%w: decode remote response: %v", ErrInvalidResponse, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if decoded.Error == "" {
			decoded.Error = fmt.Sprintf("http %d", resp.StatusCode)
		}
	}
	return decoded, nil
}

// NewComlinkHTTPHandler exposes a local ModelInvoker as a fail-closed loopback
// Comlink HTTP endpoint for testing and local host bridges.
func NewComlinkHTTPHandler(peerID string, invoker ModelInvoker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeComlinkHTTPError(w, http.StatusMethodNotAllowed, peerID, "method_not_allowed", "POST required")
			return
		}
		if invoker == nil {
			writeComlinkHTTPError(w, http.StatusInternalServerError, peerID, "nil_invoker", "server invoker is nil")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, defaultMaxResponseBytes+1))
		if err != nil {
			writeComlinkHTTPError(w, http.StatusBadRequest, peerID, "read_error", err.Error())
			return
		}
		var req RemoteInvocationRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeComlinkHTTPError(w, http.StatusBadRequest, peerID, "invalid_json", err.Error())
			return
		}
		if req.ProtocolVersion != ComlinkModelProtocolV1 {
			writeComlinkHTTPError(w, http.StatusBadRequest, peerID, "unsupported_protocol", "unsupported protocol_version")
			return
		}
		if req.PeerID != "" && peerID != "" && req.PeerID != peerID {
			writeComlinkHTTPError(w, http.StatusForbidden, peerID, "peer_mismatch", "request peer_id mismatch")
			return
		}
		wantIn, err := ComputeInputDigest(req.Invocation)
		if err != nil {
			writeComlinkHTTPError(w, http.StatusBadRequest, peerID, "invalid_invocation", err.Error())
			return
		}
		gotIn, err := NormalizeSHA256(req.InputDigest)
		if err != nil || gotIn != wantIn {
			writeComlinkHTTPError(w, http.StatusBadRequest, peerID, "digest_mismatch", "request input_digest mismatch")
			return
		}

		ctx := r.Context()
		var cancel context.CancelFunc
		if req.DeadlineUTC != nil {
			ctx, cancel = context.WithDeadline(ctx, *req.DeadlineUTC)
			defer cancel()
		}

		reply, err := invoker.Invoke(ctx, req.Invocation)
		if err != nil {
			writeComlinkHTTPError(w, http.StatusBadGateway, peerID, "invoke_failed", err.Error())
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(RemoteInvocationResponse{
			ProtocolVersion: ComlinkModelProtocolV1,
			PeerID:          peerID,
			Reply:           reply,
		})
	})
}

func writeComlinkHTTPError(w http.ResponseWriter, status int, peerID, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(RemoteInvocationResponse{
		ProtocolVersion: ComlinkModelProtocolV1,
		PeerID:          peerID,
		ErrorCode:       code,
		Error:           msg,
	})
}
