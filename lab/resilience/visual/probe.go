package visual

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultProbeTimeout   = 500 * time.Millisecond
	maxProbeResponseBytes = 1 << 20
)

// DefaultProbeEndpoints returns the default local OpenAI-compatible endpoints
// checked for a live local Qwen3 GGUF server.
func DefaultProbeEndpoints() []string {
	var eps []string
	if envURL := strings.TrimSpace(os.Getenv("COGITAMUS_QWEN3_URL")); envURL != "" {
		eps = append(eps, envURL)
	}
	eps = append(eps,
		"http://127.0.0.1:8080/v1",
		"http://127.0.0.1:11434/v1",
	)
	return eps
}

// ProbeLocalQwen3 checks endpoints for a reachable OpenAI-compatible /models
// server advertising a Qwen3 model. It never panics and fails closed to
// Reachable=false if no local Qwen3 server responds within the timeout.
func ProbeLocalQwen3(ctx context.Context, endpoints []string, client *http.Client) ProbeResult {
	if len(endpoints) == 0 {
		endpoints = DefaultProbeEndpoints()
	}
	if client == nil {
		client = &http.Client{Timeout: defaultProbeTimeout}
	}
	res := ProbeResult{
		ProbedEndpoints: append([]string(nil), endpoints...),
	}
	var reasons []string
	for _, ep := range endpoints {
		base := strings.TrimRight(strings.TrimSpace(ep), "/")
		if base == "" {
			continue
		}
		modelsURL := base + "/models"
		if strings.HasSuffix(strings.ToLower(base), "/models") {
			modelsURL = base
		}
		pctx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
		req, err := http.NewRequestWithContext(pctx, http.MethodGet, modelsURL, nil)
		if err != nil {
			cancel()
			reasons = append(reasons, fmt.Sprintf("%s: %v", modelsURL, err))
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			reasons = append(reasons, fmt.Sprintf("%s: unreachable", modelsURL))
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxProbeResponseBytes))
		resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			reasons = append(reasons, fmt.Sprintf("%s: http %d", modelsURL, resp.StatusCode))
			continue
		}
		if matched, ok := extractQwen3ModelID(body); ok {
			res.Reachable = true
			res.MatchedEndpoint = base
			res.MatchedModel = matched
			res.Detail = fmt.Sprintf("live local Qwen3 endpoint reachable at %s (model=%s)", base, matched)
			return res
		}
		reasons = append(reasons, fmt.Sprintf("%s: no qwen3 model advertised", modelsURL))
	}
	if len(reasons) == 0 {
		res.Detail = "no local Qwen3 endpoints configured"
	} else {
		res.Detail = "no live local Qwen3 GGUF server reachable (" + strings.Join(reasons, "; ") + ")"
	}
	return res
}

type openAIModelsList struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func extractQwen3ModelID(body []byte) (string, bool) {
	var list openAIModelsList
	if err := json.Unmarshal(body, &list); err != nil {
		return "", false
	}
	for _, item := range list.Data {
		id := strings.TrimSpace(item.ID)
		if strings.Contains(strings.ToLower(id), "qwen3") {
			return id, true
		}
	}
	return "", false
}
