package visual

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

const blindedSystemPrompt = `You are a blinded fresh reader. Answer the question using ONLY the provided observation entries.
Return strict JSON with keys "answer" (a single closed-vocabulary word or "unknown") and "sources" (array of 1-indexed observation integers supporting your answer, or [] if unknown).
Do not invent observations not present in the entries.`

var readerAnswerSchema = json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"},"sources":{"type":"array","items":{"type":"integer"}}},"required":["answer","sources"]}`)

// BuildBlindedPrompt constructs a sanitized BlindedPrompt from a historical
// memory arm and probe question without exposing images, ground truth, expected
// answers, or writer identity.
func BuildBlindedPrompt(mem historical.RawMemory, probe historical.RawProbe) BlindedPrompt {
	entries := make([]BlindedEntry, 0, len(mem.Entries))
	for _, e := range mem.Entries {
		norm := e.RawSceneRecord.Normalized()
		entries = append(entries, BlindedEntry{
			Observation: e.Observation,
			Object:      norm.Object,
			Color:       norm.Color,
			Position:    norm.Position,
			Action:      norm.Action,
		})
	}
	slices.SortFunc(entries, func(a, b BlindedEntry) int {
		return a.Observation - b.Observation
	})
	return BlindedPrompt{
		Question: strings.TrimSpace(probe.Question),
		Entries:  entries,
	}
}

// BuildBlindedInvocation builds a provider-agnostic model.Invocation for a
// blinded fresh reader. It attaches zero media inputs and encodes only the
// sanitized BlindedPrompt.
func BuildBlindedInvocation(modelID string, bp BlindedPrompt) (model.Invocation, error) {
	payload, err := json.Marshal(bp)
	if err != nil {
		return model.Invocation{}, fmt.Errorf("marshal blinded prompt: %w", err)
	}
	temp := 0.0
	seed := int64(42)
	return model.Invocation{
		Model:           modelID,
		SystemPrompt:    blindedSystemPrompt,
		Prompt:          string(payload),
		Temperature:     &temp,
		Seed:            &seed,
		MaxOutputTokens: 128,
		RequireJSON:     true,
		JSONSchema:      readerAnswerSchema,
	}, nil
}

// VerifyBlindedInvocation fails closed if inv leaks any image media, frame path,
// frame hash, writer name, or ground-truth/expected-answer metadata.
func VerifyBlindedInvocation(inv model.Invocation, h historical.RawHistory, writerName string) error {
	if len(inv.Media) > 0 {
		return fmt.Errorf("%w: invocation contains %d media attachments", ErrLeakageDetected, len(inv.Media))
	}
	combined := strings.ToLower(inv.SystemPrompt + "\n" + inv.Prompt)
	for _, msg := range inv.Messages {
		combined += "\n" + strings.ToLower(msg.Content)
	}
	for k, v := range inv.Metadata {
		combined += "\n" + strings.ToLower(k) + "=" + strings.ToLower(v)
	}

	// Check no frame paths or hashes leaked.
	for _, v := range h.Views {
		for _, f := range v.Frames {
			if f != "" && strings.Contains(combined, strings.ToLower(f)) {
				return fmt.Errorf("%w: frame path %q present in prompt", ErrLeakageDetected, f)
			}
		}
		for _, hash := range v.Hashes {
			if hash != "" && strings.Contains(combined, strings.ToLower(hash)) {
				return fmt.Errorf("%w: frame hash %q present in prompt", ErrLeakageDetected, hash)
			}
		}
	}

	// Check no writer name or privileged field names leaked.
	for _, forbidden := range []string{"\"truth\"", "\"expected\"", "\"grades\"", "\"writer\"", "frames/"} {
		if strings.Contains(combined, forbidden) {
			return fmt.Errorf("%w: forbidden token %s present in prompt", ErrLeakageDetected, forbidden)
		}
	}
	w := strings.ToLower(strings.TrimSpace(writerName))
	if w != "" && w != "empty" && strings.Contains(combined, w) {
		return fmt.Errorf("%w: writer identity %q present in prompt", ErrLeakageDetected, writerName)
	}
	return nil
}

// ParseReaderAnswer parses a structured JSON ReaderAnswer from model output text.
func ParseReaderAnswer(text string) (ReaderAnswer, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ReaderAnswer{}, fmt.Errorf("empty reader output")
	}
	// Strip optional markdown code fences if a live model wraps JSON.
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.Index(trimmed, "\n"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	var ans ReaderAnswer
	if err := json.Unmarshal([]byte(trimmed), &ans); err != nil {
		return ReaderAnswer{}, fmt.Errorf("decode reader answer json: %w", err)
	}
	ans.Answer = strings.ToLower(strings.TrimSpace(ans.Answer))
	if ans.Answer == "" {
		ans.Answer = spec.Unknown
	}
	if ans.Sources == nil {
		ans.Sources = []int{}
	}
	return ans, nil
}
