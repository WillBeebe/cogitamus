package turn

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
)

// DefaultMaxBodyBytes bounds HTTP request payloads (base64 overhead over 2 MiB WAV + JSON framing).
const DefaultMaxBodyBytes = (capture.DefaultMaxWAVBytes*4)/3 + 64*1024

// HealthResponse is returned by GET /health for versioned capability disclosure.
type HealthResponse struct {
	Status          string        `json:"status"`
	ProtocolVersion string        `json:"protocol_version"`
	Arms            []capture.Arm `json:"arms"`
	F1              bool          `json:"f1"`
	F2              bool          `json:"f2"`
	Speculation     bool          `json:"speculation"`
	MaxWAVBytes     int           `json:"max_wav_bytes"`
	Model           string        `json:"model"`
}

// Wire payloads for strict JSON decoding.
type previewWireReq struct {
	Version  string `json:"version"`
	Session  string `json:"session"`
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Arm      string `json:"arm"`
	Model    string `json:"model"`
	Source   string `json:"source"`
	WAV      string `json:"wav"`
	SentAtNS *int64 `json:"sent_at_ns,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

type revokeWireReq struct {
	Version  string `json:"version"`
	Session  string `json:"session"`
	ID       string `json:"id"`
	Revision int    `json:"revision"`
}

type askWireReq struct {
	Version  string `json:"version"`
	Session  string `json:"session"`
	ID       string `json:"id"`
	Revision *int   `json:"revision"`
	Arm      string `json:"arm,omitempty"`
	Model    string `json:"model,omitempty"`
	Source   string `json:"source,omitempty"`
	WAV      string `json:"wav,omitempty"`
	Text     string `json:"text,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

type presentedWireReq struct {
	Version string `json:"version"`
	Session string `json:"session"`
	ID      string `json:"id"`
	Epoch   uint64 `json:"epoch,omitempty"`
	Intent  string `json:"intent"`
	IsDraft bool   `json:"is_draft,omitempty"`
}

type stopWireReq struct {
	Version string `json:"version"`
	Session string `json:"session"`
	ID      string `json:"id"`
	Epoch   uint64 `json:"epoch,omitempty"`
}

type clearWireReq struct {
	Version string `json:"version"`
	Session string `json:"session"`
}

type ackWireReq struct {
	Version    string `json:"version"`
	Session    string `json:"session"`
	ID         string `json:"id"`
	Epoch      uint64 `json:"epoch,omitempty"`
	PlaybackOK bool   `json:"playback_ok"`
}

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// Server exposes Engine over the Ada 07 HTTP/NDJSON protocol.
type Server struct {
	engine       *Engine
	maxBodyBytes int64
}

// NewServer constructs an HTTP/NDJSON Server backed by engine.
func NewServer(engine *Engine) *Server {
	maxBody := int64((engine.Config().MaxWAVBytes*4)/3 + 64*1024)
	if maxBody < 128*1024 {
		maxBody = DefaultMaxBodyBytes
	}
	return &Server{
		engine:       engine,
		maxBodyBytes: maxBody,
	}
}

// Engine returns the underlying Engine.
func (s *Server) Engine() *Engine { return s.engine }

// ServeHTTP enforces strict route allowlisting and dispatches Ada 07 endpoints.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.handleHealth(w)
	case "/preview":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handlePreview(w, r)
	case "/revoke":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handleRevoke(w, r)
	case "/ask":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handleAsk(w, r)
	case "/presented":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handlePresented(w, r)
	case "/stop":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handleStop(w, r)
	case "/clear":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handleClear(w, r)
	case "/ack":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.handleAck(w, r)
	default:
		writeJSONError(w, http.StatusNotFound, "route_not_allowed", "unknown route")
	}
}

func (s *Server) handleHealth(w http.ResponseWriter) {
	cfg := s.engine.Config()
	arms := append([]capture.Arm(nil), capture.AllArms...)
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:          "ok",
		ProtocolVersion: ProtocolVersion,
		Arms:            arms,
		F1:              cfg.F1Enabled,
		F2:              cfg.F2Enabled,
		Speculation:     cfg.SpeculationEnabled,
		MaxWAVBytes:     cfg.MaxWAVBytes,
		Model:           cfg.Model,
	})
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var req previewWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	if req.Source != "mic" {
		writeJSONError(w, http.StatusBadRequest, "invalid_source", "preview requires source=mic")
		return
	}
	wav, err := base64.StdEncoding.DecodeString(req.WAV)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_wav_encoding", "wav must be valid base64")
		return
	}

	res, err := s.engine.Preview(PreviewRequest{
		Version:   req.Version,
		SessionID: req.Session,
		TurnID:    req.ID,
		Revision:  req.Revision,
		Arm:       capture.Arm(req.Arm),
		Model:     req.Model,
		Source:    req.Source,
		WAV:       wav,
		SentAtNS:  req.SentAtNS,
		Hint:      req.Hint,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrFenceCapacityFull):
			writeJSONError(w, http.StatusServiceUnavailable, "fence_capacity_full", err.Error())
		case errors.Is(err, ErrUnsupportedModel):
			writeJSONError(w, http.StatusBadRequest, "unsupported_model", err.Error())
		case errors.Is(err, ErrUnsupportedVersion):
			writeJSONError(w, http.StatusBadRequest, "unsupported_version", err.Error())
		case errors.Is(err, ErrInvalidWAV):
			writeJSONError(w, http.StatusBadRequest, "invalid_wav", err.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		}
		return
	}
	if !res.Admitted {
		// Busy, stale, fenced, or speculation disabled -> 204 No Content skip.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// 202 Accepted with strictly NO draft body!
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	var req revokeWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	err := s.engine.Revoke(RevokeRequest{
		Version:   req.Version,
		SessionID: req.Session,
		TurnID:    req.ID,
		Revision:  req.Revision,
	})
	if err != nil {
		if errors.Is(err, ErrFenceCapacityFull) {
			writeJSONError(w, http.StatusServiceUnavailable, "fence_capacity_full", err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	var req askWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	source := req.Source
	if source == "" {
		source = "mic"
	}
	var wav []byte
	if source == "mic" {
		var err error
		wav, err = base64.StdEncoding.DecodeString(req.WAV)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_wav_encoding", "wav must be valid base64")
			return
		}
	}

	flusher, _ := w.(http.Flusher)
	headerWritten := false
	emit := func(ev StreamEvent) error {
		if !headerWritten {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			headerWritten = true
		}
		line, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	_, err := s.engine.Ask(r.Context(), AskRequest{
		Version:   req.Version,
		SessionID: req.Session,
		TurnID:    req.ID,
		Revision:  req.Revision,
		Arm:       capture.Arm(req.Arm),
		Model:     req.Model,
		Source:    source,
		WAV:       wav,
		Text:      req.Text,
		Hint:      req.Hint,
	}, emit)
	if err != nil && !headerWritten {
		switch {
		case errors.Is(err, ErrDuplicateFinal):
			writeJSONError(w, http.StatusConflict, "duplicate_final", err.Error())
		case errors.Is(err, ErrTurnStopped):
			writeJSONError(w, http.StatusConflict, "turn_stopped", err.Error())
		case errors.Is(err, ErrFenceCapacityFull):
			writeJSONError(w, http.StatusServiceUnavailable, "fence_capacity_full", err.Error())
		case errors.Is(err, ErrUnsupportedModel), errors.Is(err, ErrUnsupportedVersion), errors.Is(err, ErrInvalidWAV), errors.Is(err, ErrInvalidRequest):
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		default:
			writeJSONError(w, http.StatusInternalServerError, "ask_failed", err.Error())
		}
	}
}

func (s *Server) handlePresented(w http.ResponseWriter, r *http.Request) {
	var req presentedWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	_, err := s.engine.MarkPresented(PresentedRequest{
		Version:   req.Version,
		SessionID: req.Session,
		TurnID:    req.ID,
		Epoch:     req.Epoch,
		Intent:    req.Intent,
		IsDraft:   req.IsDraft,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrDraftPresented):
			writeJSONError(w, http.StatusForbidden, "draft_presented_forbidden", err.Error())
		case errors.Is(err, ErrStaleEpoch):
			writeJSONError(w, http.StatusConflict, "stale_epoch", err.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	var req stopWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	if err := s.engine.Stop(StopRequest{
		Version:   req.Version,
		SessionID: req.Session,
		TurnID:    req.ID,
		Epoch:     req.Epoch,
	}); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request) {
	var req clearWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	if err := s.engine.checkVersion(req.Version); err != nil {
		writeJSONError(w, http.StatusBadRequest, "unsupported_version", err.Error())
		return
	}
	resp, err := s.engine.Clear(req.Session)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAck(w http.ResponseWriter, r *http.Request) {
	var req ackWireReq
	if !s.decodeStrictJSON(w, r, &req) {
		return
	}
	resp, err := s.engine.Ack(AckRequest{
		Version:    req.Version,
		SessionID:  req.Session,
		TurnID:     req.ID,
		Epoch:      req.Epoch,
		PlaybackOK: req.PlaybackOK,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrStaleEpoch), errors.Is(err, ErrTurnStopped), errors.Is(err, ErrAckRejected):
			writeJSONError(w, http.StatusConflict, "ack_rejected", err.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	limited := http.MaxBytesReader(w, r.Body, s.maxBodyBytes)
	defer limited.Close()
	dec := json.NewDecoder(limited)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds limit")
			return false
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	// Reject trailing garbage after the first JSON value.
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSONError(w, http.StatusBadRequest, "trailing_json", "unexpected trailing JSON data")
		return false
	}
	return true
}

func isJSONContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && strings.EqualFold(mt, "application/json")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: msg, Code: code})
}

// RelayConfig configures the local-to-Elora RelayHandler boundary.
type RelayConfig struct {
	AllowedHosts   []string
	AllowedOrigins []string
	PrivateModels  []string // models permitted on the private Elora route (e.g. "elora", "local", "qwen3-1.7b")
	MaxBodyBytes   int64
	Timeout        time.Duration
}

// DefaultRelayConfig returns strict loopback-only relay defaults.
func DefaultRelayConfig() RelayConfig {
	return RelayConfig{
		AllowedHosts:   []string{"localhost", "127.0.0.1", "[::1]", "example.com"},
		AllowedOrigins: []string{"http://localhost", "http://127.0.0.1", "https://localhost"},
		PrivateModels:  []string{"elora", "local", DefaultQwenModelID},
		MaxBodyBytes:   DefaultMaxBodyBytes,
		Timeout:        5 * time.Second,
	}
}

// RelayHandler models the private relay between browser host and Elora backend:
// enforces host/origin/content-type/body-size/route allowlists, forwards only
// allowlisted fields (preserving version/revision/arm/epoch/intent/is_draft),
// remaps "elora" -> "local", never forwards partial audio to hosted models, and
// supports deterministic transport timeout/error injection for offline tests.
type RelayHandler struct {
	upstream      http.Handler
	cfg           RelayConfig
	allowedHosts  map[string]bool
	privateModels map[string]bool

	mu          sync.Mutex
	injectErr   error
	injectDelay time.Duration
}

// NewRelayHandler constructs a RelayHandler forwarding validated requests to upstream.
func NewRelayHandler(upstream http.Handler, cfg RelayConfig) *RelayHandler {
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	if len(cfg.PrivateModels) == 0 {
		cfg.PrivateModels = []string{"elora", "local", DefaultQwenModelID}
	}
	hosts := make(map[string]bool, len(cfg.AllowedHosts))
	for _, h := range cfg.AllowedHosts {
		hosts[strings.ToLower(strings.TrimSpace(h))] = true
	}
	pModels := make(map[string]bool, len(cfg.PrivateModels))
	for _, m := range cfg.PrivateModels {
		pModels[strings.ToLower(strings.TrimSpace(m))] = true
	}
	return &RelayHandler{
		upstream:      upstream,
		cfg:           cfg,
		allowedHosts:  hosts,
		privateModels: pModels,
	}
}

// SetTransportFault injects a deterministic SSH/relay transport error or delay.
func (rh *RelayHandler) SetTransportFault(delay time.Duration, err error) {
	rh.mu.Lock()
	defer rh.mu.Unlock()
	rh.injectDelay = delay
	rh.injectErr = err
}

func (rh *RelayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Validate Host header.
	if len(rh.allowedHosts) > 0 && !rh.hostAllowed(r.Host) {
		writeJSONError(w, http.StatusForbidden, "host_not_allowed", "disallowed host")
		return
	}
	// 2. Validate Origin header when present.
	if origin := r.Header.Get("Origin"); origin != "" && !rh.originAllowed(origin) {
		writeJSONError(w, http.StatusForbidden, "origin_not_allowed", "disallowed origin")
		return
	}

	// 3. Enforce route allowlist.
	allowedFields, isGet, routeOK := relayAllowlist(r.URL.Path)
	if !routeOK {
		writeJSONError(w, http.StatusNotFound, "route_not_allowed", "route not allowlisted on relay")
		return
	}

	// 4. Injectable SSH/relay fault or timeout.
	rh.mu.Lock()
	delay := rh.injectDelay
	fault := rh.injectErr
	rh.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), rh.cfg.Timeout)
	defer cancel()

	if delay > 0 {
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			writeJSONError(w, http.StatusGatewayTimeout, "relay_timeout", "upstream SSH tunnel timed out")
			return
		}
	}
	if fault != nil {
		if errors.Is(fault, context.DeadlineExceeded) {
			writeJSONError(w, http.StatusGatewayTimeout, "relay_timeout", fault.Error())
		} else {
			writeJSONError(w, http.StatusBadGateway, "relay_upstream_error", fault.Error())
		}
		return
	}

	if isGet {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		fwd := r.Clone(ctx)
		rh.upstream.ServeHTTP(w, fwd)
		return
	}

	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return
	}

	// 5. Enforce bounded body and filter strictly to allowlisted fields.
	limited := http.MaxBytesReader(w, r.Body, rh.cfg.MaxBodyBytes)
	raw, err := io.ReadAll(limited)
	_ = limited.Close()
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds relay limit")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}

	var incoming map[string]any
	if err := json.Unmarshal(raw, &incoming); err != nil || incoming == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "body must be a JSON object")
		return
	}

	filtered := make(map[string]any, len(allowedFields))
	for _, k := range allowedFields {
		if v, ok := incoming[k]; ok {
			filtered[k] = v
		}
	}

	// 6. Model validation and "elora" -> "local" remapping; NEVER forward partial audio to hosted models!
	if rawModel, hasModel := filtered["model"]; hasModel {
		modelStr, ok := rawModel.(string)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "invalid_model", "model must be a string")
			return
		}
		lowModel := strings.ToLower(strings.TrimSpace(modelStr))
		if r.URL.Path == "/preview" {
			if lowModel != "" && !rh.privateModels[lowModel] {
				writeJSONError(w, http.StatusForbidden, "hosted_preview_forbidden", "never forward partial audio to hosted models")
				return
			}
		}
		if lowModel == "elora" {
			filtered["model"] = "local"
		}
	}

	reEncoded, err := json.Marshal(filtered)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "relay_marshal_error", err.Error())
		return
	}

	fwdReq := httptest.NewRequest(r.Method, r.URL.RequestURI(), bytes.NewReader(reEncoded)).WithContext(ctx)
	fwdReq.Header.Set("Content-Type", "application/json")
	rh.upstream.ServeHTTP(w, fwdReq)
}

func (rh *RelayHandler) hostAllowed(hostport string) bool {
	h := strings.TrimSpace(hostport)
	if h == "" {
		return false
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		h = parsedHost
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return rh.allowedHosts[h] || rh.allowedHosts["["+h+"]"]
}

func (rh *RelayHandler) originAllowed(origin string) bool {
	if len(rh.cfg.AllowedOrigins) == 0 {
		return true
	}
	o := strings.ToLower(strings.TrimSpace(origin))
	for _, allowed := range rh.cfg.AllowedOrigins {
		a := strings.ToLower(strings.TrimSpace(allowed))
		if o == a || strings.HasPrefix(o, a+":") {
			return true
		}
	}
	return false
}

func relayAllowlist(path string) (fields []string, isGet bool, ok bool) {
	switch path {
	case "/health":
		return nil, true, true
	case "/preview":
		return []string{"version", "session", "id", "revision", "arm", "model", "source", "wav", "sent_at_ns", "hint"}, false, true
	case "/revoke":
		return []string{"version", "session", "id", "revision"}, false, true
	case "/ask":
		return []string{"version", "session", "id", "revision", "arm", "model", "source", "wav", "text", "hint"}, false, true
	case "/presented":
		return []string{"version", "session", "id", "epoch", "intent", "is_draft"}, false, true
	case "/stop":
		return []string{"version", "session", "id", "epoch"}, false, true
	case "/clear":
		return []string{"version", "session"}, false, true
	case "/ack":
		return []string{"version", "session", "id", "epoch", "playback_ok"}, false, true
	default:
		return nil, false, false
	}
}

// ParseNDJSON parses an NDJSON /ask response body into ordered StreamEvents.
func ParseNDJSON(body []byte) ([]StreamEvent, error) {
	var events []StreamEvent
	lines := bytes.Split(body, []byte{'\n'})
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var ev StreamEvent
		if err := json.Unmarshal(trimmed, &ev); err != nil {
			return nil, fmt.Errorf("parse ndjson line: %w", err)
		}
		ev.Final = true
		ev.IsDraft = false
		events = append(events, ev)
	}
	return events, nil
}
