package model

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultMaxResponseBytes int64 = 16 << 20

// HTTPError describes a non-2xx HTTP response returned by an OpenAI-compatible endpoint.
type HTTPError struct {
	StatusCode int    `json:"status_code"`
	Type       string `json:"type,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"`
	Body       string `json:"body,omitempty"`
}

func (e *HTTPError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("model: openai-compat http %d (%s): %s", e.StatusCode, e.Type, e.Message)
	}
	return fmt.Sprintf("model: openai-compat http %d: %s", e.StatusCode, strings.TrimSpace(e.Body))
}

// OpenAICompatConfig configures a thin stdlib net/http client for OpenAI-compatible
// /v1/chat/completions endpoints (such as Ollama, vLLM, llama.cpp, or OpenAI).
type OpenAICompatConfig struct {
	Card             ModelCard
	BaseURL          string
	EndpointPath     string
	APIKey           string
	HTTPClient       *http.Client
	ExtraHeaders     map[string]string
	MaxResponseBytes int64
	Now              func() time.Time
}

// OpenAICompatAdapter invokes OpenAI-compatible HTTP chat-completions APIs
// using only Go's net/http and encoding/json standard libraries.
type OpenAICompatAdapter struct {
	card             ModelCard
	endpointURL      string
	apiKey           string
	client           *http.Client
	extraHeaders     map[string]string
	maxResponseBytes int64
	now              func() time.Time
}

// NewOpenAICompatAdapter validates cfg and constructs an OpenAICompatAdapter.
func NewOpenAICompatAdapter(cfg OpenAICompatConfig) (*OpenAICompatAdapter, error) {
	if err := cfg.Card.Validate(); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		ep := strings.TrimSpace(cfg.Card.Domain.ServiceEndpoint)
		if strings.HasPrefix(strings.ToLower(ep), "http://") || strings.HasPrefix(strings.ToLower(ep), "https://") {
			baseURL = ep
		}
	}
	endpointURL, err := resolveChatCompletionsURL(baseURL, cfg.EndpointPath)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	maxBytes := cfg.MaxResponseBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxResponseBytes
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	var headers map[string]string
	if cfg.ExtraHeaders != nil {
		headers = maps.Clone(cfg.ExtraHeaders)
	}
	return &OpenAICompatAdapter{
		card:             normalizeCardIdentity(cfg.Card),
		endpointURL:      endpointURL,
		apiKey:           cfg.APIKey,
		client:           client,
		extraHeaders:     headers,
		maxResponseBytes: maxBytes,
		now:              now,
	}, nil
}

func resolveChatCompletionsURL(baseURL, endpointPath string) (string, error) {
	if baseURL == "" {
		return "", fmt.Errorf("%w: base_url is required", ErrInvalidModelCard)
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: invalid base_url %q", ErrInvalidModelCard, baseURL)
	}
	trimmed := strings.TrimRight(baseURL, "/")
	if p := strings.TrimSpace(endpointPath); p != "" {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return trimmed + p, nil
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasSuffix(lower, "/chat/completions"):
		return trimmed, nil
	case strings.HasSuffix(lower, "/v1"):
		return trimmed + "/chat/completions", nil
	default:
		return trimmed + "/v1/chat/completions", nil
	}
}

// Card returns a clone of the OpenAICompatAdapter's ModelCard.
func (o *OpenAICompatAdapter) Card() ModelCard {
	return o.card.Clone()
}

// EndpointURL returns the resolved chat-completions URL.
func (o *OpenAICompatAdapter) EndpointURL() string {
	return o.endpointURL
}

type openAIChatRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIMessage       `json:"messages"`
	Temperature    *float64              `json:"temperature,omitempty"`
	Seed           *int64                `json:"seed,omitempty"`
	MaxTokens      int                   `json:"max_tokens,omitempty"`
	Stop           []string              `json:"stop,omitempty"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
	Stream         bool                  `json:"stream"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIContentPart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text,omitempty"`
	ImageURL   *openAIImageURL   `json:"image_url,omitempty"`
	InputAudio *openAIInputAudio `json:"input_audio,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type openAIResponseFormat struct {
	Type       string            `json:"type"`
	JSONSchema *openAIJSONSchema `json:"json_schema,omitempty"`
}

type openAIJSONSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type openAIChatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
}

// Invoke translates inv into an OpenAI chat-completions HTTP request, executes
// it with ctx, parses the response, and returns a SHA-256 attested reply.
func (o *OpenAICompatAdapter) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	if err := ctx.Err(); err != nil {
		return AttestedReply{}, err
	}
	if o.card.Disabled {
		return AttestedReply{}, fmt.Errorf("%w: %s", ErrModelDisabled, o.card.Identity.ID)
	}
	if inv.Model != "" && inv.Model != o.card.Identity.ID && inv.Model != o.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: invocation targets %q, card is %q",
			ErrModelMismatch, inv.Model, o.card.Identity.ID)
	}

	inDigest, err := ComputeInputDigest(inv)
	if err != nil {
		return AttestedReply{}, err
	}

	reqPayload, err := o.buildRequest(inv)
	if err != nil {
		return AttestedReply{}, err
	}
	reqBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return AttestedReply{}, fmt.Errorf("%w: marshal openai request: %v", ErrInvalidInvocation, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpointURL, bytes.NewReader(reqBytes))
	if err != nil {
		return AttestedReply{}, fmt.Errorf("%w: build http request: %v", ErrInvalidInvocation, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if o.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	for k, v := range o.extraHeaders {
		httpReq.Header.Set(k, v)
	}

	startedAt := o.now().UTC()
	resp, err := o.client.Do(httpReq)
	if err != nil {
		return AttestedReply{}, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, o.maxResponseBytes+1))
	if err != nil {
		return AttestedReply{}, fmt.Errorf("%w: read http response: %v", ErrInvalidResponse, err)
	}
	if int64(len(bodyBytes)) > o.maxResponseBytes {
		return AttestedReply{}, fmt.Errorf("%w: response exceeded %d bytes", ErrInvalidResponse, o.maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AttestedReply{}, parseOpenAIHTTPError(resp.StatusCode, bodyBytes)
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return AttestedReply{}, fmt.Errorf("%w: decode openai response: %v", ErrInvalidResponse, err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return AttestedReply{}, &HTTPError{
			StatusCode: resp.StatusCode,
			Type:       parsed.Error.Type,
			Code:       fmt.Sprint(parsed.Error.Code),
			Message:    parsed.Error.Message,
		}
	}
	if len(parsed.Choices) == 0 {
		return AttestedReply{}, fmt.Errorf("%w: openai response contained no choices", ErrInvalidResponse)
	}

	text, err := extractOpenAIContent(parsed.Choices[0].Message.Content)
	if err != nil {
		return AttestedReply{}, err
	}

	usage := TokenUsage{
		InputTokens:  parsed.Usage.PromptTokens,
		OutputTokens: parsed.Usage.CompletionTokens,
		TotalTokens:  parsed.Usage.TotalTokens,
	}
	if err := usage.Validate(); err != nil {
		return AttestedReply{}, err
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if o.card.CostPer1KTokens > 0 {
		usage.EstimatedUSD = float64(usage.EffectiveTotal()) / 1000.0 * o.card.CostPer1KTokens
	}

	reply := AttestedReply{
		Model:         o.card.Identity,
		FailureDomain: o.card.Domain,
		Text:          text,
		Usage:         usage,
		FinishReason:  parsed.Choices[0].FinishReason,
		ProviderRawID: parsed.ID,
		Latency:       maxDuration(o.now().UTC().Sub(startedAt), 0),
		AttestedAt:    o.now().UTC(),
	}
	if parsed.Model != "" && parsed.Model != o.card.Identity.Name {
		reply.Metadata = map[string]string{"wire_model": parsed.Model}
	}
	if inv.RequireJSON || len(inv.JSONSchema) > 0 {
		trimmed := strings.TrimSpace(reply.Text)
		if trimmed == "" || !json.Valid([]byte(trimmed)) {
			return AttestedReply{}, fmt.Errorf("%w: openai response is not valid JSON", ErrInvalidResponse)
		}
		reply.ParsedJSON = json.RawMessage(trimmed)
	}
	reply.InputDigest = inDigest
	reply.OutputDigest = ComputeOutputDigest(reply)
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func (o *OpenAICompatAdapter) buildRequest(inv Invocation) (openAIChatRequest, error) {
	wireModel := o.card.Identity.Name
	if wireModel == "" {
		wireModel = inv.Model
	}
	msgs := make([]openAIMessage, 0, len(inv.Messages)+2)
	if inv.SystemPrompt != "" {
		msgs = append(msgs, openAIMessage{Role: "system", Content: inv.SystemPrompt})
	}
	for _, m := range inv.Messages {
		msgs = append(msgs, openAIMessage{Role: m.Role, Content: m.Content})
	}
	if inv.Prompt != "" || len(inv.Media) > 0 {
		if len(inv.Media) == 0 {
			msgs = append(msgs, openAIMessage{Role: "user", Content: inv.Prompt})
		} else {
			parts := make([]openAIContentPart, 0, len(inv.Media)+1)
			if inv.Prompt != "" {
				parts = append(parts, openAIContentPart{Type: "text", Text: inv.Prompt})
			}
			for _, m := range inv.Media {
				part, err := mediaToOpenAIPart(m)
				if err != nil {
					return openAIChatRequest{}, err
				}
				parts = append(parts, part)
			}
			msgs = append(msgs, openAIMessage{Role: "user", Content: parts})
		}
	}

	req := openAIChatRequest{
		Model:       wireModel,
		Messages:    msgs,
		Temperature: inv.Temperature,
		Seed:        inv.Seed,
		MaxTokens:   inv.MaxOutputTokens,
		Stop:        inv.StopSequences,
		Stream:      false,
	}
	if len(inv.JSONSchema) > 0 {
		req.ResponseFormat = &openAIResponseFormat{
			Type: "json_schema",
			JSONSchema: &openAIJSONSchema{
				Name:   "response",
				Strict: true,
				Schema: inv.JSONSchema,
			},
		}
	} else if inv.RequireJSON {
		req.ResponseFormat = &openAIResponseFormat{Type: "json_object"}
	}
	return req, nil
}

func mediaToOpenAIPart(m MediaInput) (openAIContentPart, error) {
	kind := normalizeToken(m.Kind)
	mime := normalizeToken(m.MIMEType)
	switch {
	case kind == "image" || strings.HasPrefix(mime, "image/"):
		var targetURL string
		switch {
		case len(m.Data) > 0:
			if mime == "" {
				mime = "image/jpeg"
			}
			targetURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(m.Data)
		case strings.TrimSpace(m.URI) != "":
			targetURL = strings.TrimSpace(m.URI)
		default:
			return openAIContentPart{}, fmt.Errorf("%w: image media %q requires data or uri for HTTP transport", ErrInvalidInvocation, m.Label)
		}
		return openAIContentPart{
			Type:     "image_url",
			ImageURL: &openAIImageURL{URL: targetURL},
		}, nil
	case kind == "audio" || strings.HasPrefix(mime, "audio/"):
		if len(m.Data) == 0 {
			return openAIContentPart{}, fmt.Errorf("%w: audio media %q requires raw data for HTTP transport", ErrInvalidInvocation, m.Label)
		}
		format := strings.TrimPrefix(mime, "audio/")
		if format == "" {
			format = "wav"
		}
		return openAIContentPart{
			Type: "input_audio",
			InputAudio: &openAIInputAudio{
				Data:   base64.StdEncoding.EncodeToString(m.Data),
				Format: format,
			},
		}, nil
	default:
		return openAIContentPart{}, fmt.Errorf("%w: unsupported media kind %q (%s)", ErrInvalidInvocation, m.Kind, m.MIMEType)
	}
}

func extractOpenAIContent(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(trimmed, &parts); err == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Text)
		}
		return sb.String(), nil
	}
	return "", fmt.Errorf("%w: unsupported choice message content shape", ErrInvalidResponse)
}

func parseOpenAIHTTPError(status int, body []byte) error {
	httpErr := &HTTPError{
		StatusCode: status,
		Body:       string(body),
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && envelope.Error.Message != "" {
		httpErr.Message = envelope.Error.Message
		httpErr.Type = envelope.Error.Type
		if envelope.Error.Code != nil {
			httpErr.Code = fmt.Sprint(envelope.Error.Code)
		}
	}
	return httpErr
}
