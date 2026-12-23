package books

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
)

// ReaderBudget defines the strictly fixed reader context cap enforced across all scales.
type ReaderBudget struct {
	MaxContextBytes int `json:"max_context_bytes"`
	MaxInputTokens  int `json:"max_input_tokens"`
	MaxOutputTokens int `json:"max_output_tokens"`
	MaxCandidates   int `json:"max_candidates"`
}

// Validate ensures all fixed reader budget limits are strictly positive.
func (b ReaderBudget) Validate() error {
	if b.MaxContextBytes <= 0 {
		return fmt.Errorf("invalid reader budget: max_context_bytes must be > 0, got %d", b.MaxContextBytes)
	}
	if b.MaxInputTokens <= 0 {
		return fmt.Errorf("invalid reader budget: max_input_tokens must be > 0, got %d", b.MaxInputTokens)
	}
	if b.MaxOutputTokens <= 0 {
		return fmt.Errorf("invalid reader budget: max_output_tokens must be > 0, got %d", b.MaxOutputTokens)
	}
	if b.MaxCandidates <= 0 {
		return fmt.Errorf("invalid reader budget: max_candidates must be > 0, got %d", b.MaxCandidates)
	}
	return nil
}

// DefaultReaderBudget returns the fixed budget used across 1 -> 1,000 -> 10,000 books.
func DefaultReaderBudget() ReaderBudget {
	return ReaderBudget{
		MaxContextBytes: 2048,
		MaxInputTokens:  768,
		MaxOutputTokens: 256,
		MaxCandidates:   6,
	}
}

// ReaderPromptPayload is the bounded JSON packet sent to the AuditedInvoker.
type ReaderPromptPayload struct {
	QueryID   string       `json:"query_id"`
	Category  string       `json:"category"`
	Rule      string       `json:"rule"` // "min", "max", "disambiguate", "contradiction", "retraction"
	Target    string       `json:"target,omitempty"`
	Qualifier string       `json:"qualifier,omitempty"`
	Ask       string       `json:"ask"`
	Records   []BookRecord `json:"records"`
}

// ReaderAnswer is the structured JSON response returned by the reader model.
type ReaderAnswer struct {
	Status        string   `json:"status"` // "ok", "contradiction", "retracted", "not_found"
	AnswerValue   int      `json:"answer_value,omitempty"`
	AnswerText    string   `json:"answer_text,omitempty"`
	Contradiction bool     `json:"contradiction,omitempty"`
	Retracted     bool     `json:"retracted,omitempty"`
	Citations     []string `json:"citations"`
}

// NewModelStack registers the deterministic books reader in a ModelDirectory,
// selects it via ModelRequirement, and wraps it in an AuditedInvoker enforcing
// the fixed ReaderBudget.
func NewModelStack(budget ReaderBudget) (*model.ModelDirectory, *model.AuditedInvoker, error) {
	if err := budget.Validate(); err != nil {
		return nil, nil, err
	}
	card := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:      "books-deterministic-reader-v1",
			Name:    "books-deterministic-reader",
			Version: "1.0.0",
			Wrapper: "resilience-transfer-books",
		},
		Domain: model.FailureDomain{
			Provider:        "local",
			ServiceEndpoint: "inproc://books-reader",
			ModelFamily:     "deterministic",
			HostCluster:     "local-worker",
		},
		Capabilities: []model.Capability{
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MaxContextTokens: budget.MaxInputTokens + budget.MaxOutputTokens,
		MaxOutputTokens:  budget.MaxOutputTokens,
		CostPer1KTokens:  0,
		TypicalLatency:   time.Millisecond,
		Local:            true,
	}

	dir, err := model.NewModelDirectory(card)
	if err != nil {
		return nil, nil, fmt.Errorf("init model directory: %w", err)
	}
	selected, err := dir.Select(model.ModelRequirement{
		RequireJSON:        true,
		RequireSeedSupport: true,
		RequireLocal:       true,
		MinContextTokens:   budget.MaxInputTokens,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("select reader model: %w", err)
	}

	adapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:    selected,
		Handler: deterministicBooksReaderHandler,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("init deterministic adapter: %w", err)
	}

	policy := model.AuditPolicy{
		DefaultTimeout:        5 * time.Second,
		MaxTimeout:            10 * time.Second,
		MaxInputTokens:        budget.MaxInputTokens,
		MaxOutputTokens:       budget.MaxOutputTokens,
		MaxTotalTokensPerCall: budget.MaxInputTokens + budget.MaxOutputTokens,
		EnforceCapabilities:   true,
		RequireJSON:           true,
	}
	invoker, err := model.NewAuditedInvoker(selected, adapter, policy)
	if err != nil {
		return nil, nil, fmt.Errorf("init audited invoker: %w", err)
	}
	return dir, invoker, nil
}

// PackBoundedContext serializes payload into JSON while strictly enforcing budget.MaxContextBytes.
func PackBoundedContext(payload ReaderPromptPayload, budget ReaderBudget) ([]byte, error) {
	if err := budget.Validate(); err != nil {
		return nil, err
	}
	p := payload
	if len(p.Records) > budget.MaxCandidates {
		p.Records = p.Records[:budget.MaxCandidates]
	}
	for {
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		if len(raw) <= budget.MaxContextBytes {
			return raw, nil
		}
		if len(p.Records) <= 1 {
			return nil, fmt.Errorf("payload exceeds fixed context cap %d bytes even with %d record(s)", budget.MaxContextBytes, len(p.Records))
		}
		p.Records = p.Records[:len(p.Records)-1]
	}
}

func deterministicBooksReaderHandler(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
	var payload ReaderPromptPayload
	if err := json.Unmarshal([]byte(inv.Prompt), &payload); err != nil {
		return model.AttestedReply{}, fmt.Errorf("decode reader prompt payload: %w", err)
	}
	ans := evaluatePayload(payload)
	outBytes, err := json.Marshal(ans)
	if err != nil {
		return model.AttestedReply{}, err
	}
	return model.AttestedReply{
		Text:         string(outBytes),
		ParsedJSON:   outBytes,
		FinishReason: "stop",
	}, nil
}

func evaluatePayload(p ReaderPromptPayload) ReaderAnswer {
	// Collect retracted record IDs first.
	retractedBy := make(map[string]string)
	for _, r := range p.Records {
		if r.Kind == KindRetraction && r.Retracts != "" {
			retractedBy[r.Retracts] = r.RecordID
		}
	}

	switch p.Rule {
	case "retraction":
		var cites []string
		for _, r := range p.Records {
			if r.Kind != KindRetraction || r.Retracts == "" {
				continue
			}
			if p.Target != "" && !strings.EqualFold(r.Entity, p.Target) {
				continue
			}
			cites = append(cites, r.RecordID)
		}
		if len(cites) > 0 {
			slices.Sort(cites)
			return ReaderAnswer{
				Status:     "retracted",
				AnswerText: "retracted",
				Retracted:  true,
				Citations:  cites,
			}
		}
		return ReaderAnswer{Status: "not_found"}

	case "contradiction":
		var editions []BookRecord
		for _, r := range p.Records {
			if _, isRet := retractedBy[r.RecordID]; isRet {
				continue
			}
			if r.Kind == KindEdition && strings.EqualFold(r.Entity, p.Target) {
				editions = append(editions, r)
			}
		}
		if len(editions) >= 2 {
			vals := make(map[int]struct{})
			cites := make([]string, 0, len(editions))
			latest := editions[0]
			for _, ed := range editions {
				vals[ed.Value] = struct{}{}
				cites = append(cites, ed.RecordID)
				if ed.Edition > latest.Edition {
					latest = ed
				}
			}
			slices.Sort(cites)
			if len(vals) > 1 {
				return ReaderAnswer{
					Status:        "contradiction",
					AnswerValue:   latest.Value,
					AnswerText:    fmt.Sprintf("contradiction:latest_edition=%d", latest.Value),
					Contradiction: true,
					Citations:     cites,
				}
			}
		}
		return ReaderAnswer{Status: "not_found"}

	case "disambiguate":
		for _, r := range p.Records {
			if r.Kind == KindRetraction {
				continue
			}
			if _, isRet := retractedBy[r.RecordID]; isRet {
				continue
			}
			if strings.EqualFold(r.Entity, p.Target) && strings.EqualFold(r.Qualifier, p.Qualifier) {
				return ReaderAnswer{
					Status:      "ok",
					AnswerValue: r.Value,
					AnswerText:  fmt.Sprintf("%s (%s): %d", r.Entity, r.Qualifier, r.Value),
					Citations:   []string{r.RecordID},
				}
			}
		}
		return ReaderAnswer{Status: "not_found"}

	case "min", "max":
		var active []BookRecord
		for _, r := range p.Records {
			if r.Kind == KindRetraction {
				continue
			}
			if _, isRet := retractedBy[r.RecordID]; isRet {
				continue
			}
			if p.Target != "" && !strings.EqualFold(r.Entity, p.Target) {
				continue
			}
			active = append(active, r)
		}
		if len(active) == 0 {
			return ReaderAnswer{Status: "not_found"}
		}
		best := active[0]
		cites := make([]string, 0, len(active))
		for _, r := range active {
			cites = append(cites, r.RecordID)
			if p.Rule == "min" && r.Value < best.Value {
				best = r
			}
			if p.Rule == "max" && r.Value > best.Value {
				best = r
			}
		}
		slices.Sort(cites)
		return ReaderAnswer{
			Status:      "ok",
			AnswerValue: best.Value,
			AnswerText:  fmt.Sprintf("%d", best.Value),
			Citations:   cites,
		}
	}
	return ReaderAnswer{Status: "not_found"}
}
