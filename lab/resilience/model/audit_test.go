package model

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAuditedInvokerAttestationAndStats(t *testing.T) {
	card := makeTestCard("qwen-local", "qwen3-vl:2b-instruct", "ollama", "http://127.0.0.1:4191", "qwen3", "local-gpu",
		CapabilityText, CapabilityVision, CapabilityStructuredJSON, CapabilityDeterministicSeed)
	card.CostPer1KTokens = 0.01

	fixedNow := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	det, err := NewDeterministicAdapter(DeterministicConfig{
		Card: card,
		Responses: map[string]string{
			"analyze": `{"object":"mug","color":"red","position":"left","action":"still"}`,
		},
		Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}

	audited, err := NewAuditedInvoker(card, det, AuditPolicy{
		DefaultTimeout:      time.Second,
		MaxCalls:            3,
		TotalTokenBudget:    5000,
		EnforceCapabilities: true,
	}, WithAuditClock(func() time.Time { return fixedNow }))
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	seed := int64(17)
	inv := Invocation{
		Prompt:      "analyze",
		Seed:        &seed,
		RequireJSON: true,
		Media: []MediaInput{
			{Kind: "image", MIMEType: "image/jpeg", Data: []byte("frame-bytes"), Label: "f1"},
		},
	}

	reply, err := audited.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("audited.Invoke: %v", err)
	}
	if err := VerifyAttestation(inv, reply); err != nil {
		t.Fatalf("VerifyAttestation failed: %v", err)
	}
	if len(reply.ParsedJSON) == 0 || !reply.Synthetic {
		t.Fatalf("expected parsed JSON and Synthetic=true, got parsed=%q synthetic=%v", reply.ParsedJSON, reply.Synthetic)
	}
	if reply.Usage.EstimatedUSD <= 0 {
		t.Fatalf("expected non-zero EstimatedUSD, got %v", reply.Usage.EstimatedUSD)
	}

	stats := audited.Stats()
	if stats.Calls != 1 || stats.Succeeded != 1 || stats.Failed != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	records := audited.Records()
	if len(records) != 1 || records[0].InputDigest != reply.InputDigest || records[0].OutputDigest != reply.OutputDigest {
		t.Fatalf("unexpected audit records: %+v", records)
	}
}

func TestAuditedInvokerDeadlines(t *testing.T) {
	card := makeTestCard("slow-model", "slow", "local", "http://127.0.0.1:1", "fam", "cluster", CapabilityText)

	// Inner ignores ctx and sleeps longer than MaxTimeout to prove AuditedInvoker cuts off promptly.
	slowInner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		time.Sleep(150 * time.Millisecond)
		return AttestedReply{Text: "too late"}, nil
	})
	audited, err := NewAuditedInvoker(card, slowInner, AuditPolicy{
		MaxTimeout: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	start := time.Now()
	_, err = audited.Invoke(context.Background(), Invocation{Prompt: "hello"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 120*time.Millisecond {
		t.Fatalf("deadline enforcement waited too long (%v)", elapsed)
	}

	// Already canceled context must fail before touching inner invoker.
	var called atomic.Bool
	guardedInner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		called.Store(true)
		return AttestedReply{Text: "should not run"}, nil
	})
	audited2, err := NewAuditedInvoker(card, guardedInner, AuditPolicy{})
	if err != nil {
		t.Fatalf("NewAuditedInvoker 2: %v", err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := audited2.Invoke(canceledCtx, Invocation{Prompt: "hello"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if called.Load() {
		t.Fatal("inner invoker was called despite pre-canceled context")
	}
}

func TestAuditedInvokerBudgetsAndConcurrentEnforcement(t *testing.T) {
	card := makeTestCard("budget-model", "budget", "openai", "https://api.example/v1", "fam", "cluster", CapabilityText)
	card.CostPer1KTokens = 1.0 // $1 per 1000 tokens -> $0.10 per 100 tokens

	inner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		return AttestedReply{
			Text:  "ok",
			Usage: TokenUsage{InputTokens: 60, OutputTokens: 40, TotalTokens: 100},
		}, nil
	})

	// Test MaxCalls = 2 and MaxCostUSD = 0.25.
	audited, err := NewAuditedInvoker(card, inner, AuditPolicy{
		MaxCalls:   2,
		MaxCostUSD: 0.25,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	var wg sync.WaitGroup
	var okCount, errCount atomic.Int32
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := audited.Invoke(context.Background(), Invocation{Prompt: "hi"})
			if err == nil {
				okCount.Add(1)
			} else if errors.Is(err, ErrBudgetExceeded) {
				errCount.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if okCount.Load() != 2 || errCount.Load() != 3 {
		t.Fatalf("expected 2 succeeded and 3 ErrBudgetExceeded, got ok=%d err=%d", okCount.Load(), errCount.Load())
	}

	// Test per-call output token cap and cumulative token cap.
	auditedTok, err := NewAuditedInvoker(card, inner, AuditPolicy{
		MaxOutputTokens:  30, // inner returns 40 -> must fail closed post-flight
		TotalTokenBudget: 500,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker tok: %v", err)
	}
	if _, err := auditedTok.Invoke(context.Background(), Invocation{Prompt: "hi"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded when output_tokens=40 > max=30, got %v", err)
	}
	// Pre-flight rejection when requested MaxOutputTokens exceeds policy cap.
	if _, err := auditedTok.Invoke(context.Background(), Invocation{Prompt: "hi", MaxOutputTokens: 35}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected pre-flight ErrBudgetExceeded, got %v", err)
	}

	// Sequential cumulative TotalTokenBudget exhaustion (each call uses 100 tokens).
	auditedCum, err := NewAuditedInvoker(card, inner, AuditPolicy{
		TotalTokenBudget: 150,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker cum: %v", err)
	}
	if _, err := auditedCum.Invoke(context.Background(), Invocation{Prompt: "first"}); err != nil {
		t.Fatalf("first cumulative call failed: %v", err)
	}
	if _, err := auditedCum.Invoke(context.Background(), Invocation{Prompt: "second"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected post-flight cumulative ErrBudgetExceeded, got %v", err)
	}
	if _, err := auditedCum.Invoke(context.Background(), Invocation{Prompt: "third"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected pre-flight cumulative ErrBudgetExceeded, got %v", err)
	}
}

func TestAuditedInvokerRejectsTamperingAndCapabilityViolations(t *testing.T) {
	card := makeTestCard("text-only", "text-only", "local", "http://127.0.0.1:4191", "fam", "cluster", CapabilityText)

	// Inner returns a mismatched output digest.
	tamperedOut := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		return AttestedReply{
			Text:         "actual output",
			OutputDigest: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		}, nil
	})
	audited, err := NewAuditedInvoker(card, tamperedOut, AuditPolicy{EnforceCapabilities: true})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}
	if _, err := audited.Invoke(context.Background(), Invocation{Prompt: "hello"}); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered inner output_digest, got %v", err)
	}

	// Capability check rejects vision input on text-only card.
	if _, err := audited.Invoke(context.Background(), Invocation{
		Prompt: "describe",
		Media:  []MediaInput{{Kind: "image", MIMEType: "image/jpeg", Data: []byte{1, 2, 3}}},
	}); !errors.Is(err, ErrInvalidInvocation) {
		t.Fatalf("expected ErrInvalidInvocation for missing CapabilityVision, got %v", err)
	}

	// Domain mismatch from inner reply fails closed.
	wrongDomain := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		return AttestedReply{
			Text:          "ok",
			FailureDomain: FailureDomain{Provider: "other-provider"},
		}, nil
	})
	auditedDomain, err := NewAuditedInvoker(card, wrongDomain, AuditPolicy{})
	if err != nil {
		t.Fatalf("NewAuditedInvoker domain: %v", err)
	}
	if _, err := auditedDomain.Invoke(context.Background(), Invocation{Prompt: "hello"}); !errors.Is(err, ErrDomainMismatch) {
		t.Fatalf("expected ErrDomainMismatch, got %v", err)
	}
}

func TestAuditedInvokerPolicyRequireJSONWithInvocationRequireJSONFalse(t *testing.T) {
	card := makeTestCard("qwen-json", "qwen3-vl:2b-instruct", "ollama", "http://127.0.0.1:4191", "qwen3", "local-gpu",
		CapabilityText, CapabilityStructuredJSON)

	fixedNow := time.Date(2026, 12, 23, 3, 5, 0, 0, time.UTC)
	det, err := NewDeterministicAdapter(DeterministicConfig{
		Card: card,
		Responses: map[string]string{
			"hi": `{"status":"ok","count":2}`,
		},
		Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}

	audited, err := NewAuditedInvoker(card, det, AuditPolicy{
		RequireJSON:         true,
		EnforceCapabilities: true,
	}, WithAuditClock(func() time.Time { return fixedNow }))
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	inv := Invocation{Prompt: "hi"} // RequireJSON=false, len(JSONSchema)==0
	reply, err := audited.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("audited.Invoke with policy RequireJSON=true failed: %v", err)
	}
	if string(reply.ParsedJSON) != `{"status":"ok","count":2}` {
		t.Fatalf("expected ParsedJSON populated, got %q", reply.ParsedJSON)
	}
	if err := VerifyAttestation(inv, reply); err != nil {
		t.Fatalf("VerifyAttestation failed: %v", err)
	}
	records := audited.Records()
	if len(records) != 1 || records[0].OutputDigest != reply.OutputDigest || records[0].ReceiptDigest != reply.ReceiptDigest {
		t.Fatalf("audit record digests do not match final reply: rec=%+v reply=%+v", records, reply)
	}

	// Non-JSON text from inner adapter still fails closed with ErrInvalidResponse.
	detNonJSON, err := NewDeterministicAdapter(DeterministicConfig{
		Card: card,
		Responses: map[string]string{
			"plain": "not valid json",
		},
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter non-json: %v", err)
	}
	auditedNonJSON, err := NewAuditedInvoker(card, detNonJSON, AuditPolicy{RequireJSON: true})
	if err != nil {
		t.Fatalf("NewAuditedInvoker non-json: %v", err)
	}
	if _, err := auditedNonJSON.Invoke(context.Background(), Invocation{Prompt: "plain"}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("expected ErrInvalidResponse for non-JSON reply under policy RequireJSON=true, got %v", err)
	}

	// Tampered inner output_digest still fails closed with ErrDigestMismatch under policy RequireJSON=true.
	tamperedInner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		inDig, _ := inv.Digest()
		return AttestedReply{
			Text:         `{"status":"ok"}`,
			InputDigest:  inDig,
			OutputDigest: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		}, nil
	})
	auditedTampered, err := NewAuditedInvoker(card, tamperedInner, AuditPolicy{RequireJSON: true})
	if err != nil {
		t.Fatalf("NewAuditedInvoker tampered: %v", err)
	}
	if _, err := auditedTampered.Invoke(context.Background(), inv); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered inner reply, got %v", err)
	}
}

func TestAuditedInvokerPartialFailureDomainBackfillAndMismatch(t *testing.T) {
	card := makeTestCard("qwen-dom", "qwen3-vl:2b-instruct", "ollama", "http://127.0.0.1:4191", "qwen3", "local-gpu",
		CapabilityText, CapabilityStructuredJSON)
	card.Domain.Region = "us-west"

	inv := Invocation{Prompt: "hi"}
	inDig, _ := inv.Digest()

	partialInner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		rep := AttestedReply{
			Model:         ModelIdentity{ID: card.Identity.ID},
			FailureDomain: FailureDomain{Provider: "ollama"},
			Text:          "ok",
			InputDigest:   inDig,
		}
		rep.OutputDigest = ComputeOutputDigest(rep)
		rep.ReceiptDigest = ComputeReceiptDigest(rep)
		return rep, nil
	})
	audited, err := NewAuditedInvoker(card, partialInner, AuditPolicy{})
	if err != nil {
		t.Fatalf("NewAuditedInvoker partial domain: %v", err)
	}
	reply, err := audited.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("Invoke with matching partial FailureDomain failed: %v", err)
	}
	if err := reply.FailureDomain.ValidateForDiversity(); err != nil {
		t.Fatalf("expected backfilled FailureDomain to satisfy ValidateForDiversity, got %v (%+v)", err, reply.FailureDomain)
	}
	if reply.FailureDomain.ServiceEndpoint != card.Domain.ServiceEndpoint ||
		reply.FailureDomain.ModelFamily != card.Domain.ModelFamily ||
		reply.FailureDomain.HostCluster != card.Domain.HostCluster ||
		reply.FailureDomain.Region != card.Domain.Region {
		t.Fatalf("partial FailureDomain was not backfilled cleanly: %+v", reply.FailureDomain)
	}
	if err := VerifyAttestation(inv, reply); err != nil {
		t.Fatalf("VerifyAttestation failed after domain backfill: %v", err)
	}

	// Partial domain with a mismatching cluster must still fail closed.
	mismatchInner := ModelInvokerFunc(func(ctx context.Context, inv Invocation) (AttestedReply, error) {
		return AttestedReply{
			Text:          "ok",
			FailureDomain: FailureDomain{Provider: "ollama", HostCluster: "wrong-cluster"},
		}, nil
	})
	auditedMismatch, err := NewAuditedInvoker(card, mismatchInner, AuditPolicy{})
	if err != nil {
		t.Fatalf("NewAuditedInvoker mismatch domain: %v", err)
	}
	if _, err := auditedMismatch.Invoke(context.Background(), inv); !errors.Is(err, ErrDomainMismatch) {
		t.Fatalf("expected ErrDomainMismatch for mismatching cluster, got %v", err)
	}
}
